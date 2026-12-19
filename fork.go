package dscope

import (
	"cmp"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// TheoryOfScopeFork documents the semantics and typical uses of Fork.
const TheoryOfScopeFork = `
dscope fork theory:
- Fork creates a new branch of the definition lineage: a scope that contains
  every definition of the scope it was forked from, with the new definitions
  layered on top. There is no child-parent relationship between scopes: the
  original and the fork are independent branches, and forking or overriding
  in one never changes the definitions of the other.
- The innermost definition of a type is the effective one: forking a
  definition for an inherited type overrides it, and forking a type the
  original lacks adds it.
- Override triggers fine-grained recomputation: the overridden type and its
  transitive dependents re-evaluate lazily in the new scope, while untouched
  providers keep the cached values they had in the original.
- Fine-grained recomputation is sound only when providers are pure functions
  of their declared dependencies. Providers that reach into the scope
  dynamically through InjectStruct, Fork, or Reset are re-evaluated
  pessimistically whenever a Fork adds definitions.
- Typical uses: add definitions as an application boots, override a dependency
  with a mock or stub in tests, and layer environment-specific variants on a
  common base.
`

const TheoryOfScopeIdentity = `
dscope scope identity theory:
- A scope's identity is its sorted set of effective output mappings, each
  containing the output type, its provider definition type, and the output
  position, summarized as a 128-bit digest. Definition instances do not enter
  the identity: two scopes with the same mappings have the same shape, so they
  share analysis results. Partial overrides can leave different outputs of one
  multi-output provider effective, so definition types alone are not a shape.
- The identity is a cache key. Two different shapes with one digest would share
  a forker and hand out wrong values, so the digest is 128 bits wide, seeded per
  process, and folds every hashed word through a bijective mixer. An adversary
  cannot compute a colliding shape without the seeds, and the seeds never leave
  the process.
- Signatures and fork keys are process-local. They are never persisted, so a
  digest does not survive a restart and must never be compared across processes.
`

const TheoryOfScopeForkFlatten = `
dscope fork flatten theory:
- Fork can be called any number of times. Repeated forking never grows the
  value stack without bound, so lookups never slow down over time.
- Each Fork appends one sorted layer onto the scope's value stack.
- A Fork whose definitions change no effective value adds no layer: the new
  scope shares the value stack of its base.
- Appending flattens the stack first when it is deeper than an internal
  threshold, and always when the base layer is a lazy reset layer, because a
  search needs a single sorted stack.
- The layer of a Fork holds the definitions the fork adds and the inherited
  types whose recomputation those definitions affect. It marks an affected type
  instead of copying it and refreshes the type on first access; the cache of
  fresh initializers comes into existence at that access. A Fork therefore pays
  neither for the size of the affected set nor for the values the new scope
  never resolves.
- Uncached fork analysis preserves layer precedence without pairwise duplicate
  scans. Metadata work scales with the number of mappings and layers, not with
  the square of the mapping count.
- Flattening is transparent: effective values and override semantics are
  preserved. Compaction scales with mappings and layers rather than pairwise
  duplicate comparisons. Users never need to compact scopes manually.
`

// @@ai keep flat-layer lookups allocation free

const TheoryOfTypeGranularity = `
dscope type granularity theory:
- Type granularity bounds recomputation precision: the finer the type
  definitions, the narrower the recomputation scope when a value is updated.
- Prefer single-value types over composite types with multiple mutable fields.
  Splitting a composite into per-field types lets an update recompute only the
  providers that depend on the changed field, leaving consumers of the other
  fields cached.
`

const (
	stackHeightLimit       = 16
	forkInlineInitializers = 1
)

const (
	forkerKindGeneral uint8 = iota
	forkerKindEmpty
	forkerKindSingleFunc1
	forkerKindSingleFunc2
)

type _DefSpec struct {
	numValues uint16
	isPointer bool
}

type _ForkerMulti struct {
	NewValuesTemplate []_Value
	DefSpecs          []_DefSpec
	PosesAtSorted     []posAtSorted
}

type _Forker struct {
	val0TypeInfo *_TypeInfo
	val1TypeInfo *_TypeInfo
	multi        *_ForkerMulti
	ResetIDs     []_TypeID
	Signature    _Hash
	val0ID       _TypeID
	val1ID       _TypeID
	kind         uint8
	swap2        bool
}

// posAtSorted represents the index of a value within the sorted slice of new values.
type posAtSorted int

// _ForkBundle places layer at offset 0 so returning &bundle.layer needs no
// pointer offset arithmetic.
type _ForkBundle struct {
	layer _StackedMap
	init0 _Initializer
}

type _ForkBundleReset struct {
	layer _StackedMap
	init0 _Initializer
	extra _StackedMapExtra
	reset _ResetState
}

type _ForkBundle2 struct {
	layer _StackedMap
	extra _StackedMapExtra
	val1  [1]_Value
	inits [2]_Initializer
}

type _ForkBundle2Reset struct {
	layer _StackedMap
	extra _StackedMapExtra
	reset _ResetState
	val1  [1]_Value
	inits [2]_Initializer
}

type _DefOrigin struct {
	defIndex    int
	defType     reflect.Type
	outputIndex int
}

func (o _DefOrigin) String() string {
	if o.outputIndex < 0 {
		return fmt.Sprintf("definition #%d (%v)", o.defIndex+1, o.defType)
	}
	return fmt.Sprintf("definition #%d (%v, output %d)", o.defIndex+1, o.defType, o.outputIndex)
}

func throwNilDef(def any, isPtr bool) {
	if isPtr {
		panic(errWith(ErrBadArgument, "%T nil pointer provided", def))
	}
	panic(errWith(ErrBadArgument, "%T nil function provided", def))
}

func validateDefinition(def any) {
	if def == nil {
		panic(errWith(ErrBadArgument, "nil definition"))
	}
	validateDefinitionWithType(def, reflect.TypeOf(def))
}

func validateDefinitionEntry(def any, entry *_TypeIDCacheEntry) {
	flag := uint8(entry.defTypeFlag.Load())
	if flag == defTypeValidFunc {
		if reflect.ValueOf(def).IsNil() {
			throwNilDef(def, false)
		}
		return
	}
	if flag == defTypeValidPtr {
		meta := getOrBuildDefMeta(entry)
		if def == meta.nilPtr {
			throwNilDef(def, true)
		}
		return
	}
	validateDefinitionWithTypeSlow(def, entry)
}

func validateDefinitionWithType(def any, defType reflect.Type) {
	if defType == nil {
		panic(errWith(ErrBadArgument, "nil definition"))
	}
	validateDefinitionEntry(def, getTypeEntry(defType))
}

func validateDefinitionWithTypeSlow(def any, entry *_TypeIDCacheEntry) {
	defType := entry.typ
	switch defType.Kind() {
	case reflect.Func:
		if reflect.ValueOf(def).IsNil() {
			throwNilDef(def, false)
		}
		if defType.NumOut() == 0 {
			entry.defTypeFlag.Store(uint32(defTypeInvalid))
			panic(errWith(ErrBadArgument, "%T returns nothing", def))
		}
		if defType.IsVariadic() {
			entry.defTypeFlag.Store(uint32(defTypeInvalid))
			panic(errWith(ErrBadArgument, "%T is variadic, variadic provider functions are not supported", def))
		}
		entry.defTypeFlag.Store(uint32(defTypeValidFunc))
	case reflect.Pointer:
		if reflect.ValueOf(def).IsNil() {
			throwNilDef(def, true)
		}
		entry.defTypeFlag.Store(uint32(defTypeValidPtr))
	default:
		entry.defTypeFlag.Store(uint32(defTypeInvalid))
		panic(errWith(ErrBadArgument, "%T is not a valid definition", def))
	}
}

func getOrBuildDefMeta(entry *_TypeIDCacheEntry) *_DefTypeMeta {
	if m := entry.defMeta.Load(); m != nil {
		return m
	}
	return buildDefMetaSlow(entry)
}

func buildDefMetaSlow(entry *_TypeIDCacheEntry) *_DefTypeMeta {
	defType := entry.typ
	defID := entry.id
	meta := new(_DefTypeMeta)
	switch defType.Kind() {
	case reflect.Func:
		numIn := defType.NumIn()
		var deps []_TypeID
		if numIn > 0 {
			deps = make([]_TypeID, numIn)
			for i := range numIn {
				deps[i] = getTypeID(defType.In(i))
			}
		}
		numOut := defType.NumOut()
		vals := make([]_Value, numOut)
		infos := make([]_TypeInfo, numOut)
		for i := range numOut {
			outID := getTypeID(defType.Out(i))
			infos[i] = _TypeInfo{
				DefType:      defType,
				DefTypeID:    defID,
				Position:     i,
				Dependencies: deps,
			}
			vals[i] = _Value{
				id:       outID,
				typeInfo: &infos[i],
			}
		}
		meta.values = vals
		if numIn == 0 && numOut == 1 {
			meta.singleFunc1 = true
			outID := uint64(vals[0].id)
			dID := uint64(defID)
			meta.emptySig = _Hash{
				hashWord(hashWord(hashWord(hashWord(hashSeeds[0], 3), outID), dID), 0),
				hashWord(hashWord(hashWord(hashWord(hashSeeds[1], 3), outID), dID), 0),
			}
		}
	case reflect.Pointer:
		meta.isPointer = true
		meta.nilPtr = reflect.Zero(defType).Interface()
		outID := getTypeID(defType.Elem())
		info := &_TypeInfo{
			DefType:   defType,
			DefTypeID: defID,
		}
		meta.values = []_Value{{
			id:       outID,
			typeInfo: info,
		}}
	}
	if entry.defMeta.CompareAndSwap(nil, meta) {
		return meta
	}
	return entry.defMeta.Load()
}

func checkDuplicateOutputs(ids []_TypeID, origins []_DefOrigin) {
	if len(ids) <= 8 {
		for i, id := range ids {
			for j, existing := range ids[:i] {
				if existing == id {
					panic(errWith(ErrBadDefinition, "%v has multiple definitions in the same Fork call: %s and %s", typeIDToType(id), origins[j], origins[i]))
				}
			}
		}
		return
	}
	if !isStrictlyIncreasingTypeIDs(ids) {
		checkDuplicateOutputsMap(ids, origins)
	}
}

func isStrictlyIncreasingTypeIDs(ids []_TypeID) bool {
	i := 1
	for ; i+31 < len(ids); i += 32 {
		if ids[i] <= ids[i-1] ||
			ids[i+1] <= ids[i] ||
			ids[i+2] <= ids[i+1] ||
			ids[i+3] <= ids[i+2] ||
			ids[i+4] <= ids[i+3] ||
			ids[i+5] <= ids[i+4] ||
			ids[i+6] <= ids[i+5] ||
			ids[i+7] <= ids[i+6] ||
			ids[i+8] <= ids[i+7] ||
			ids[i+9] <= ids[i+8] ||
			ids[i+10] <= ids[i+9] ||
			ids[i+11] <= ids[i+10] ||
			ids[i+12] <= ids[i+11] ||
			ids[i+13] <= ids[i+12] ||
			ids[i+14] <= ids[i+13] ||
			ids[i+15] <= ids[i+14] ||
			ids[i+16] <= ids[i+15] ||
			ids[i+17] <= ids[i+16] ||
			ids[i+18] <= ids[i+17] ||
			ids[i+19] <= ids[i+18] ||
			ids[i+20] <= ids[i+19] ||
			ids[i+21] <= ids[i+20] ||
			ids[i+22] <= ids[i+21] ||
			ids[i+23] <= ids[i+22] ||
			ids[i+24] <= ids[i+23] ||
			ids[i+25] <= ids[i+24] ||
			ids[i+26] <= ids[i+25] ||
			ids[i+27] <= ids[i+26] ||
			ids[i+28] <= ids[i+27] ||
			ids[i+29] <= ids[i+28] ||
			ids[i+30] <= ids[i+29] ||
			ids[i+31] <= ids[i+30] {
			return false
		}
	}
	for ; i < len(ids); i++ {
		if ids[i] <= ids[i-1] {
			return false
		}
	}
	return true
}

func checkDuplicateOutputsMap(ids []_TypeID, origins []_DefOrigin) {
	positions := make(map[_TypeID]int, len(ids))
	for i, id := range ids {
		if j, ok := positions[id]; ok {
			panic(errWith(ErrBadDefinition, "%v has multiple definitions in the same Fork call: %s and %s", typeIDToType(id), origins[j], origins[i]))
		}
		positions[id] = i
	}
}

func newForkBundle(base *_StackedMap, numValues int) *_ForkBundle {
	bundle := new(_ForkBundle)
	initStackedMapLayer(&bundle.layer, base, numValues)
	return bundle
}

func newForker(scope Scope, defs []any) *_Forker {
	return newForkerWithTypes(scope, defs, nil)
}

func dependencyLoopPath(path []_TypeID, id _TypeID) string {
	start := 0
	for i, pathID := range path {
		if pathID == id {
			start = i
			break
		}
	}
	buf := new(strings.Builder)
	for _, pathID := range path[start:] {
		buf.WriteString(typeIDToType(pathID).String())
		buf.WriteString(" -> ")
	}
	buf.WriteString(typeIDToType(id).String())
	return buf.String()
}

func scopeSignatureSorted(values []_Value) _Hash {
	h0, h1 := hashSeeds[0], hashSeeds[1]
	nWords := uint64(3 * len(values))
	h0 = hashWord(h0, nWords)
	h1 = hashWord(h1, nWords)
	for _, value := range values {
		defID := value.typeInfo.DefTypeID
		if defID == 0 {
			defID = getTypeID(value.typeInfo.DefType)
		}
		idWord := uint64(value.id)
		defWord := uint64(defID)
		posWord := uint64(_TypeID(value.typeInfo.Position))
		h0 = hashWord(hashWord(hashWord(h0, idWord), defWord), posWord)
		h1 = hashWord(hashWord(hashWord(h1, idWord), defWord), posWord)
	}
	return _Hash{h0, h1}
}

func scopeSignature(values []_Value) _Hash {
	slices.SortFunc(values, func(a, b _Value) int {
		return cmp.Compare(a.id, b.id)
	})
	return scopeSignatureSorted(values)
}

func newForkerWithTypes(scope Scope, defs []any, defTypes []reflect.Type) *_Forker {
	if scope.values == nil && len(defs) == 1 {
		var t0 reflect.Type
		if defTypes != nil {
			t0 = defTypes[0]
		} else {
			t0 = reflect.TypeOf(defs[0])
		}
		e0 := getTypeEntry(t0)
		meta := getOrBuildDefMeta(e0)
		if meta.singleFunc1 && !isAlwaysProvided(meta.values[0].id) {
			return &_Forker{
				val0TypeInfo: meta.values[0].typeInfo,
				Signature:    meta.emptySig,
				val0ID:       meta.values[0].id,
				kind:         forkerKindSingleFunc1,
			}
		}
	}

	var entriesBuf [8]*_TypeIDCacheEntry
	var entries []*_TypeIDCacheEntry
	if defTypes != nil {
		if len(defTypes) <= len(entriesBuf) {
			entries = entriesBuf[:len(defTypes)]
		} else {
			entries = make([]*_TypeIDCacheEntry, len(defTypes))
		}
		for i, t := range defTypes {
			entries[i] = getTypeEntry(t)
		}
	} else {
		if len(defs) <= len(entriesBuf) {
			entries = entriesBuf[:len(defs)]
		} else {
			entries = make([]*_TypeIDCacheEntry, len(defs))
		}
		for i, def := range defs {
			entries[i] = getTypeEntry(reflect.TypeOf(def))
		}
	}
	return newForkerWithEntries(scope, entries)
}

func mergeSortedMetaValues(dst, sortedNew, baseValues []_Value) ([]_Value, _TypeID) {
	dst = slices.Grow(dst, len(sortedNew)+len(baseValues))
	var maxID _TypeID
	if n := len(sortedNew); n > 0 {
		maxID = sortedNew[n-1].id
	}
	if n := len(baseValues); n > 0 && baseValues[n-1].id > maxID {
		maxID = baseValues[n-1].id
	}
	i, j := 0, 0
	for i < len(sortedNew) && j < len(baseValues) {
		newValue, baseValue := sortedNew[i], baseValues[j]
		switch {
		case newValue.id < baseValue.id:
			dst = append(dst, newValue)
			i++
		case newValue.id > baseValue.id:
			dst = append(dst, baseValue)
			j++
		default:
			dst = append(dst, newValue)
			i++
			j++
		}
	}
	dst = append(dst, sortedNew[i:]...)
	dst = append(dst, baseValues[j:]...)
	return dst, maxID
}

func mergeSortedMetaLayers(base *_StackedMap, sortedNew []_Value, dst []_Value) ([]_Value, _TypeID) {
	var cursorBuf [stackHeightLimit + 3]_MetaMergeCursor
	cursors := cursorBuf[:0]
	if len(sortedNew) > 0 {
		cursors = append(cursors, _MetaMergeCursor{values: sortedNew})
	}
	total := len(sortedNew)
	for cur := base; cur != nil; {
		if cur.isLazyReset() {
			cur = cur.extra.reset.base
			continue
		}
		if cur.count > 2 {
			cursors = append(cursors, _MetaMergeCursor{values: cur.extra.values})
			total += int(cur.count)
		} else if cur.count > 0 {
			cursors = append(cursors, _MetaMergeCursor{layer: cur})
			total += int(cur.count)
		}
		cur = cur.Next
	}
	dst = slices.Grow(dst, total)
	for len(cursors) > 1 {
		var selected _Value
		var minID _TypeID
		for i := range cursors {
			v, _ := cursors[i].peek()
			if i == 0 || v.id < minID {
				selected, minID = v, v.id
			}
		}
		dst = append(dst, selected)
		active := cursors[:0]
		for i := range cursors {
			cursor := cursors[i]
			if v, _ := cursor.peek(); v.id == minID {
				cursor.pos++
			}
			if _, ok := cursor.peek(); ok {
				active = append(active, cursor)
			}
		}
		cursors = active
	}
	if len(cursors) == 1 {
		dst = cursors[0].appendTo(dst)
	}
	if len(dst) == 0 {
		return dst, 0
	}
	return dst, dst[len(dst)-1].id
}

func collectEffectiveMeta(base *_StackedMap, sortedNew []_Value, dst []_Value) ([]_Value, _TypeID) {
	if len(dst) == 0 && base != nil {
		if base.Next == nil && base.count > 2 && !base.isLazyReset() {
			return mergeSortedMetaValues(dst, sortedNew, base.extra.values)
		}
		if base.Len()+len(sortedNew) >= 32 {
			return mergeSortedMetaLayers(base, sortedNew, dst)
		}
	}

	var maxID _TypeID
	dst = append(dst, sortedNew...)
	for _, v := range sortedNew {
		if v.id > maxID {
			maxID = v.id
		}
	}
	for cur := base; cur != nil; {
		if cur.isLazyReset() {
			cur = cur.extra.reset.base
			continue
		}
		switch cur.count {
		case 0:
		case 1:
			dst, maxID = appendUniqueMetaValue(dst, cur.val0, maxID)
		case 2:
			dst, maxID = appendUniqueMetaValue(dst, cur.val0, maxID)
			dst, maxID = appendUniqueMetaValue(dst, cur.extra.values[0], maxID)
		default:
			for _, d := range cur.extra.values {
				dst, maxID = appendUniqueMetaValue(dst, d, maxID)
			}
		}
		cur = cur.Next
	}
	slices.SortFunc(dst, func(a, b _Value) int {
		return cmp.Compare(a.id, b.id)
	})
	return dst, maxID
}

type _MetaMergeCursor struct {
	layer      *_StackedMap
	values     []_Value
	refreshers *_FlattenRefresher
	pos        int
}

func (c *_MetaMergeCursor) peek() (_Value, bool) {
	if c.layer == nil {
		if c.pos >= len(c.values) {
			return _Value{}, false
		}
		return c.values[c.pos], true
	}
	if c.pos >= int(c.layer.count) {
		return _Value{}, false
	}
	if c.pos == 0 {
		return c.layer.val0, true
	}
	if c.layer.count == 2 {
		return c.layer.extra.values[0], true
	}
	return c.layer.extra.values[c.pos], true
}

func (c *_MetaMergeCursor) appendTo(dst []_Value) []_Value {
	if c.values != nil {
		dst = append(dst, c.values[c.pos:]...)
		c.pos = len(c.values)
		return dst
	}
	for {
		v, ok := c.peek()
		if !ok {
			return dst
		}
		dst = append(dst, v)
		c.pos++
	}
}

func appendUniqueMetaValue(dst []_Value, d _Value, maxID _TypeID) ([]_Value, _TypeID) {
	for i := range dst {
		if dst[i].id == d.id {
			return dst, maxID
		}
	}
	if d.id > maxID {
		maxID = d.id
	}
	return append(dst, d), maxID
}

func findSortedValue(sorted []_Value, id _TypeID) (_Value, bool) {
	n := len(sorted)
	if n > 0 {
		firstID := sorted[0].id
		lastID := sorted[n-1].id
		if lastID-firstID == _TypeID(n-1) {
			if id < firstID || id > lastID {
				return _Value{}, false
			}
			return sorted[int(id-firstID)], true
		}
	}
	left, right := uint(0), uint(n)
	for left < right {
		mid := (left + right) >> 1
		midID := sorted[mid].id
		if midID > id {
			right = mid
		} else if midID < id {
			left = mid + 1
		} else {
			return sorted[mid], true
		}
	}
	return _Value{}, false
}

func newForkerWithEntries(scope Scope, entries []*_TypeIDCacheEntry) *_Forker {
	if scope.values == nil && len(entries) == 1 {
		meta := getOrBuildDefMeta(entries[0])
		if meta.singleFunc1 && !isAlwaysProvided(meta.values[0].id) {
			return &_Forker{
				val0TypeInfo: meta.values[0].typeInfo,
				Signature:    meta.emptySig,
				val0ID:       meta.values[0].id,
				kind:         forkerKindSingleFunc1,
			}
		}
	}

	var newValsBuf [8]_Value
	newValuesTemplate := newValsBuf[:0]
	var redefinedBuf [8]_TypeID
	redefinedIDs := redefinedBuf[:0]
	var originIDsBuf [8]_TypeID
	var originsBuf [8]_DefOrigin
	newDefOrigins := originIDsBuf[:0]
	origins := originsBuf[:0]
	var specsBuf [8]_DefSpec
	defSpecs := specsBuf[:0]

	for defIdx, entry := range entries {
		defType := entry.typ
		meta := getOrBuildDefMeta(entry)
		if meta.isPointer {
			v := meta.values[0]
			origin := _DefOrigin{defIndex: defIdx, defType: defType, outputIndex: -1}
			newDefOrigins = append(newDefOrigins, v.id)
			origins = append(origins, origin)
			numValues := uint16(0)
			if !isAlwaysProvided(v.id) {
				newValuesTemplate = append(newValuesTemplate, v)
				numValues = 1
				if _, ok := scope.values.loadMeta(v.id); ok {
					redefinedIDs = append(redefinedIDs, v.id)
				}
			}
			defSpecs = append(defSpecs, _DefSpec{numValues: numValues, isPointer: true})
		} else {
			numValues := uint16(0)
			for i, v := range meta.values {
				origin := _DefOrigin{defIndex: defIdx, defType: defType, outputIndex: i}
				newDefOrigins = append(newDefOrigins, v.id)
				origins = append(origins, origin)
				if isAlwaysProvided(v.id) {
					continue
				}
				newValuesTemplate = append(newValuesTemplate, v)
				numValues++
				if _, ok := scope.values.loadMeta(v.id); ok {
					redefinedIDs = append(redefinedIDs, v.id)
				}
			}
			defSpecs = append(defSpecs, _DefSpec{numValues: numValues})
		}
	}
	checkDuplicateOutputs(newDefOrigins, origins)
	if len(redefinedIDs) > 1 {
		slices.Sort(redefinedIDs)
	}

	var sortedBuf [8]_Value
	var posesBuf [8]posAtSorted
	var sortedNew []_Value
	var posesAtSorted []posAtSorted
	nNew := len(newValuesTemplate)
	if nNew <= 1 {
		sortedNew = newValuesTemplate
		if nNew == 1 {
			posesAtSorted = posesBuf[:1]
			posesAtSorted[0] = 0
		}
	} else if nNew == 2 {
		posesAtSorted = posesBuf[:2]
		sortedNew = sortedBuf[:2]
		if newValuesTemplate[0].id < newValuesTemplate[1].id {
			posesAtSorted[0], posesAtSorted[1] = 0, 1
			sortedNew[0], sortedNew[1] = newValuesTemplate[0], newValuesTemplate[1]
		} else {
			posesAtSorted[0], posesAtSorted[1] = 1, 0
			sortedNew[0], sortedNew[1] = newValuesTemplate[1], newValuesTemplate[0]
		}
	} else {
		posesAtSorted = make([]posAtSorted, nNew)
		type posAtTemplate int
		posesAtTemplate := make([]posAtTemplate, nNew)
		for i := range nNew {
			posesAtTemplate[i] = posAtTemplate(i)
		}
		slices.SortFunc(posesAtTemplate, func(a, b posAtTemplate) int {
			return cmp.Compare(newValuesTemplate[a].id, newValuesTemplate[b].id)
		})
		sortedNew = make([]_Value, nNew)
		for i, j := range posesAtTemplate {
			posesAtSorted[j] = posAtSorted(i)
			sortedNew[i] = newValuesTemplate[j]
		}
	}

	var effectiveBuf [48]_Value
	effective, maxID := collectEffectiveMeta(scope.values, sortedNew, effectiveBuf[:0])
	resetIDs := analyzeForkDependencies(scope.values, effective, maxID, redefinedIDs, nNew > 0)
	signature := scopeSignatureSorted(effective)

	if nNew == 0 && len(resetIDs) == 0 {
		return &_Forker{
			Signature: scope.signature,
			kind:      forkerKindEmpty,
		}
	}
	if len(defSpecs) == 1 && nNew == 1 && !defSpecs[0].isPointer {
		return &_Forker{
			val0TypeInfo: newValuesTemplate[0].typeInfo,
			ResetIDs:     resetIDs,
			Signature:    signature,
			val0ID:       newValuesTemplate[0].id,
			kind:         forkerKindSingleFunc1,
		}
	}
	if len(defSpecs) == 2 && nNew == 2 &&
		defSpecs[0].numValues == 1 && defSpecs[1].numValues == 1 &&
		!defSpecs[0].isPointer && !defSpecs[1].isPointer {
		return &_Forker{
			val0TypeInfo: newValuesTemplate[0].typeInfo,
			val1TypeInfo: newValuesTemplate[1].typeInfo,
			ResetIDs:     resetIDs,
			Signature:    signature,
			val0ID:       newValuesTemplate[0].id,
			val1ID:       newValuesTemplate[1].id,
			kind:         forkerKindSingleFunc2,
			swap2:        posesAtSorted[0] != 0,
		}
	}

	heapVals := slices.Clone(newValuesTemplate)
	heapSpecs := slices.Clone(defSpecs)
	heapPoses := slices.Clone(posesAtSorted)
	return &_Forker{
		multi: &_ForkerMulti{
			NewValuesTemplate: heapVals,
			DefSpecs:          heapSpecs,
			PosesAtSorted:     heapPoses,
		},
		ResetIDs:  resetIDs,
		Signature: signature,
		kind:      forkerKindGeneral,
	}
}

// validateBackwardForkValues validates graphs whose dependency edges all point
// towards smaller type IDs. Such a graph is acyclic by construction.
func validateBackwardForkValues(effective []_Value) (bool, error) {
	if len(effective) == 0 {
		return true, nil
	}
	firstID := effective[0].id
	lastID := effective[len(effective)-1].id
	contiguous := lastID-firstID == _TypeID(len(effective)-1)
	for i := range effective {
		value := &effective[i]
		dependencies := value.typeInfo.Dependencies
		if len(dependencies) == 0 {
			continue
		}
		for _, depID := range dependencies {
			if isAlwaysProvided(depID) {
				continue
			}
			if depID >= value.id {
				return false, nil
			}
			if contiguous {
				if depID >= firstID {
					continue
				}
			} else if _, ok := findSortedValue(effective, depID); ok {
				continue
			}
			return true, errWith(
				ErrDependencyNotFound,
				"dependency not found in definition %v, no definition for %v",
				value.typeInfo.DefType,
				typeIDToType(depID),
			)
		}
	}
	return true, nil
}

func analyzeForkDependencies(
	base *_StackedMap,
	effective []_Value,
	maxID _TypeID,
	redefinedIDs []_TypeID,
	hasNewDefs bool,
) []_TypeID {
	if base == nil && len(redefinedIDs) == 0 {
		validated, err := validateBackwardForkValues(effective)
		if err != nil {
			panic(err)
		}
		if validated {
			return nil
		}
	}

	var smallStates [256]uint8
	var denseStates []uint8
	var sparseStates map[_TypeID]uint8
	useSmall := int(maxID) < len(smallStates)
	useDense := useSmall || uint64(maxID) <= uint64(len(effective))*4+256
	getState := func(id _TypeID) uint8 {
		if useSmall {
			return smallStates[id]
		}
		if denseStates != nil {
			return denseStates[id]
		}
		if sparseStates != nil {
			return sparseStates[id]
		}
		return 0
	}
	setState := func(id _TypeID, st uint8) {
		if useSmall {
			smallStates[id] = st
			return
		}
		if useDense {
			if denseStates == nil {
				denseStates = make([]uint8, int(maxID)+1)
			}
			denseStates[id] = st
			return
		}
		if sparseStates == nil {
			sparseStates = make(map[_TypeID]uint8, len(effective))
		}
		sparseStates[id] = st
	}

	var pathBuf [32]_TypeID
	path := pathBuf[:0]
	var traverse func(value _Value) (bool, error)
	traverse = func(value _Value) (bool, error) {
		id := value.id
		switch getState(id) {
		case 1:
			return false, errors.Join(
				fmt.Errorf("found dependency loop in definition %v", value.typeInfo.DefType),
				ErrDependencyLoop,
				fmt.Errorf("path: %s", dependencyLoopPath(path, id)),
			)
		case 2:
			return false, nil
		case 3:
			return true, nil
		}

		setState(id, 1)
		reset := containsID(redefinedIDs, id)
		path = append(path, id)
		for _, depID := range value.typeInfo.Dependencies {
			if isAlwaysProvided(depID) {
				if hasNewDefs {
					reset = true
				}
				continue
			}
			depValue, ok := findSortedValue(effective, depID)
			if !ok {
				path = path[:len(path)-1]
				return false, errWith(ErrDependencyNotFound, "dependency not found in definition %v, no definition for %v", value.typeInfo.DefType, typeIDToType(depID))
			}
			depResets, err := traverse(depValue)
			if err != nil {
				path = path[:len(path)-1]
				return false, err
			}
			reset = reset || depResets
		}
		path = path[:len(path)-1]
		if reset {
			setState(id, 3)
		} else {
			setState(id, 2)
		}
		return reset, nil
	}

	if len(redefinedIDs) == 0 {
		for i := range effective {
			value := &effective[i]
			if len(value.typeInfo.Dependencies) == 0 {
				continue
			}
			if _, err := traverse(*value); err != nil {
				panic(err)
			}
		}
	} else {
		for i := range effective {
			value := &effective[i]
			if len(value.typeInfo.Dependencies) == 0 && !containsID(redefinedIDs, value.id) {
				continue
			}
			if _, err := traverse(*value); err != nil {
				panic(err)
			}
		}
	}

	if base == nil {
		return nil
	}
	var resetIDs []_TypeID
	for _, value := range effective {
		id := value.id
		if getState(id) != 3 || containsID(redefinedIDs, id) {
			continue
		}
		if _, ok := base.loadMeta(id); ok {
			resetIDs = append(resetIDs, id)
		}
	}
	return resetIDs
}

func (f *_Forker) Fork(s Scope, defs []any) Scope {
	if f.kind == forkerKindSingleFunc1 {
		base := s.values
		if base != nil && (base.isLazyReset() || base.Height > stackHeightLimit) {
			base = base.flatten()
		}
		if len(f.ResetIDs) == 0 {
			bundle := new(_ForkBundle)
			layer := &bundle.layer
			if base != nil {
				layer.Next = base
				layer.Height = base.Height + 1
				if hb := base.hot.Load(); hb != nil && hb.id != f.val0ID {
					layer.hot.Store(hb)
				}
			} else {
				layer.Height = 1
			}
			layer.count = 1
			bundle.init0.Def = defs[0]
			layer.val0 = _Value{
				initializer: &bundle.init0,
				typeInfo:    f.val0TypeInfo,
				id:          f.val0ID,
			}
			return Scope{values: layer, signature: f.Signature}
		}
		return f.applySingleFunc1Reset(base, defs[0])
	}
	return f.forkNonSingle1(s, defs)
}

func (f *_Forker) applySingleFunc1Reset(base *_StackedMap, def0 any) Scope {
	if base != nil && base.count == 1 && base.extra != nil {
		if reset := base.extra.reset; reset != nil && reset.base == nil && reset.ids != nil &&
			base.val0.id == f.val0ID && slices.Equal(*reset.ids, f.ResetIDs) {
			// Replace an equivalent partial reset layer instead of stacking
			// another one. The new scope gets a fresh reset cache.
			base = base.Next
		}
	}
	bundle := new(_ForkBundleReset)
	layer := &bundle.layer
	if base != nil {
		layer.Next = base
		layer.Height = base.Height + 1
	} else {
		layer.Height = 1
	}
	layer.count = 1
	bundle.init0.Def = def0
	layer.val0 = _Value{
		initializer: &bundle.init0,
		typeInfo:    f.val0TypeInfo,
		id:          f.val0ID,
	}
	bundle.reset.ids = &f.ResetIDs
	bundle.extra.reset = &bundle.reset
	layer.extra = &bundle.extra
	return Scope{values: layer, signature: f.Signature}
}

func (f *_Forker) applySingleFunc2(s Scope, d0, d1 any) Scope {
	base := s.values
	if base != nil && (base.isLazyReset() || base.Height > stackHeightLimit) {
		base = base.flatten()
	}
	if len(f.ResetIDs) == 0 {
		bundle := new(_ForkBundle2)
		layer := &bundle.layer
		if base != nil {
			layer.Next = base
			layer.Height = base.Height + 1
			if hb := base.hot.Load(); hb != nil && hb.id != f.val0ID && hb.id != f.val1ID {
				layer.hot.Store(hb)
			}
		} else {
			layer.Height = 1
		}
		layer.count = 2
		bundle.inits[0].Def = d0
		bundle.inits[1].Def = d1
		v0 := _Value{initializer: &bundle.inits[0], typeInfo: f.val0TypeInfo, id: f.val0ID}
		v1 := _Value{initializer: &bundle.inits[1], typeInfo: f.val1TypeInfo, id: f.val1ID}
		if !f.swap2 {
			layer.val0 = v0
			bundle.val1[0] = v1
		} else {
			layer.val0 = v1
			bundle.val1[0] = v0
		}
		bundle.extra.values = bundle.val1[:]
		layer.extra = &bundle.extra
		return Scope{values: layer, signature: f.Signature}
	}
	return f.applySingleFunc2Reset(base, d0, d1)
}

func (f *_Forker) applySingleFunc2Reset(base *_StackedMap, d0, d1 any) Scope {
	if base != nil && base.count == 2 && base.extra != nil {
		if reset := base.extra.reset; reset != nil && reset.base == nil && reset.ids != nil &&
			slices.Equal(*reset.ids, f.ResetIDs) {
			v1 := base.extra.values[0]
			if (base.val0.id == f.val0ID && v1.id == f.val1ID) ||
				(base.val0.id == f.val1ID && v1.id == f.val0ID) {
				// Replace an equivalent partial reset layer instead of stacking
				// another one. The new scope gets a fresh reset cache.
				base = base.Next
			}
		}
	}
	bundle := new(_ForkBundle2Reset)
	layer := &bundle.layer
	if base != nil {
		layer.Next = base
		layer.Height = base.Height + 1
	} else {
		layer.Height = 1
	}
	layer.count = 2
	bundle.inits[0].Def = d0
	bundle.inits[1].Def = d1
	v0 := _Value{initializer: &bundle.inits[0], typeInfo: f.val0TypeInfo, id: f.val0ID}
	v1 := _Value{initializer: &bundle.inits[1], typeInfo: f.val1TypeInfo, id: f.val1ID}
	if !f.swap2 {
		layer.val0 = v0
		bundle.val1[0] = v1
	} else {
		layer.val0 = v1
		bundle.val1[0] = v0
	}
	bundle.extra.values = bundle.val1[:]
	bundle.reset.ids = &f.ResetIDs
	bundle.extra.reset = &bundle.reset
	layer.extra = &bundle.extra
	return Scope{values: layer, signature: f.Signature}
}

func (f *_Forker) forkNonSingle1(s Scope, defs []any) Scope {
	switch f.kind {
	case forkerKindSingleFunc2:
		return f.applySingleFunc2(s, defs[0], defs[1])
	case forkerKindEmpty:
		return Scope{values: s.values, signature: f.Signature}
	default:
		return f.forkGeneral(s, defs)
	}
}

func (f *_Forker) forkGeneral(s Scope, defs []any) Scope {
	base := s.values
	if base != nil && (base.isLazyReset() || base.Height > stackHeightLimit) {
		base = base.flatten()
	}
	m := f.multi
	var nVals int
	var nDefs int
	if m != nil {
		nVals = len(m.NewValuesTemplate)
		nDefs = len(m.DefSpecs)
	}
	if len(f.ResetIDs) > 0 && base != nil && base.extra != nil {
		if reset := base.extra.reset; reset != nil && reset.base == nil && reset.ids != nil &&
			slices.Equal(*reset.ids, f.ResetIDs) && base.count == int32(nVals) {
			sameOutputs := true
			for _, template := range m.NewValuesTemplate {
				found := base.val0.id == template.id
				if !found && base.count == 2 {
					found = base.extra.values[0].id == template.id
				}
				if !found && base.count > 2 {
					for _, value := range base.extra.values {
						if value.id == template.id {
							found = true
							break
						}
					}
				}
				if !found {
					sameOutputs = false
					break
				}
			}
			if sameOutputs {
				// Only the layer's own outputs may be replaced. Inherited values
				// in lower layers must remain reachable.
				base = base.Next
			}
		}
	}

	var layer *_StackedMap
	if nDefs == 1 {
		bundle := newForkBundle(base, nVals)
		layer = &bundle.layer
		init0 := &bundle.init0
		spec := m.DefSpecs[0]
		initInitializer(init0, defs[0], spec.isPointer)
		for valueIdx := range int(spec.numValues) {
			template := m.NewValuesTemplate[valueIdx]
			template.initializer = init0
			layer.setAt(int(m.PosesAtSorted[valueIdx]), template)
		}
	} else {
		layer = newStackedMapLayer(base, nVals)
		if nDefs > 0 {
			initializers := make([]_Initializer, nDefs)
			valueIdx := 0
			for defIdx, def := range defs {
				spec := m.DefSpecs[defIdx]
				initializer := &initializers[defIdx]
				initInitializer(initializer, def, spec.isPointer)
				for range int(spec.numValues) {
					template := m.NewValuesTemplate[valueIdx]
					template.initializer = initializer
					layer.setAt(int(m.PosesAtSorted[valueIdx]), template)
					valueIdx++
				}
			}
		}
	}

	layer.buildIndex()
	if len(f.ResetIDs) > 0 {
		layer.markRefresh(&f.ResetIDs)
	}
	return Scope{values: layer, signature: f.Signature}
}
