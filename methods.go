package dscope

import (
	"reflect"
)

const TheoryOfModuleMethodDiscovery = `
dscope module method discovery theory:
- Each root object has its own discovery state: distinct roots of the same type
  each contribute bound methods, while pointer levels and module fields inside
  one root share one visit set.
- A method promoted into an enclosing type by an embedded module is collected
  once: discovery descends into the embedded module only for the module-typed
  fields it holds, skipping every method already collected with the same name
  and signature. If several levels use one name with different signatures,
  each collected signature remains eligible for comparison. Composing modules
  by embedding therefore never provides the same type twice.
- A struct passed by value is made addressable first so methods with pointer
  receivers are discovered; a typed nil pointer on a chain is materialised
  unless the chain ends in an interface. For an addressable struct, a nil
  anonymous module pointer is allocated in place so promoted methods remain
  bound to the original receiver; an anonymous interface holding a typed nil
  pointer is materialised when its field is settable. Unexported fields are not
  visited. A nil anonymous module pointer, interface, or nil dynamic pointer in
  an unexported field with exported methods is rejected because it cannot be
  materialised safely.
- Pointer levels of one object are visited once, so recursive module fields do
  not collect the same intermediate pointer method set twice.
- A terminal non-nil interface follows its dynamic value; methods are
  discovered from that receiver, not from the interface wrapper. A nil terminal
  interface, or a nil interface at the end of a pointer chain, is a bad
  argument naming the original pointer type.
- Discovery accepts finite pointer chains; recursive pointer types are invalid
  inputs because they have no concrete terminal value from which module fields
  can be discovered.
- Invalid discovery inputs produce structured dscope errors and must never
  cause unbounded traversal.
`

func validateFiniteMethodsPointerChain(typ reflect.Type) {
	if typ.Kind() != reflect.Pointer {
		return
	}
	next := typ.Elem()
	if next.Kind() != reflect.Pointer {
		return
	}
	slow := next
	fast := next.Elem()
	for fast.Kind() == reflect.Pointer {
		if slow == fast {
			panic(errWith(ErrBadArgument, "recursive pointer type %v", slow))
		}
		nextFast := fast.Elem()
		if nextFast.Kind() != reflect.Pointer {
			return
		}
		slow = slow.Elem()
		fast = nextFast.Elem()
	}
}

// sameMethodSignature reports whether two method types describe the same
// receiver-free signature. A method type carries its receiver as the first
// parameter, and a promoted method changes the receiver while keeping its
// signature, so the receiver must be excluded from the comparison.
func sameMethodSignature(a, b reflect.Type) bool {
	if a.NumIn() != b.NumIn() || a.NumOut() != b.NumOut() || a.IsVariadic() != b.IsVariadic() {
		return false
	}
	for i := 1; i < a.NumIn(); i++ {
		if a.In(i) != b.In(i) {
			return false
		}
	}
	for i := range a.NumOut() {
		if a.Out(i) != b.Out(i) {
			return false
		}
	}
	return true
}

// methodVisitType returns the visit key for a method receiver type. Defined
// pointer types have no methods; collectMethods discovers the method set of
// their unnamed pointer form, so both forms must share one visit key.
func methodVisitType(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer && t.Name() != "" {
		return reflect.PtrTo(t.Elem())
	}
	return t
}

func isModuleFieldType(t reflect.Type) bool {
	if t.Kind() != reflect.Pointer {
		return t.Implements(isModuleType)
	}
	seen := make(map[reflect.Type]bool)
	for {
		if t.Implements(isModuleType) {
			return true
		}
		if t.Kind() != reflect.Pointer || seen[t] {
			return false
		}
		seen[t] = true
		t = t.Elem()
	}
}

// collectMethods appends the methods of v that are not already collected from
// an enclosing embedded type, and records each collected method name and
// signature into names. A method with the same name and signature as a
// collected one is a Go-promoted duplicate of the same logical provider;
// a method with a different signature is shadowed, not promoted, and is kept.
// names keeps all collected signatures for a name so that an intermediate
// embedded module cannot hide an earlier signature from deeper modules.
func collectMethods(v reflect.Value, names map[string][]reflect.Type) []any {
	if v.Kind() == reflect.Pointer && v.Type().Name() != "" {
		// A defined pointer type has no methods of its own. Discover the
		// method set of the unnamed pointer to its element instead.
		v = v.Convert(reflect.PtrTo(v.Type().Elem()))
	}
	t := v.Type()
	var ret []any
	for i := range v.NumMethod() {
		method := t.Method(i)
		signatures := names[method.Name]
		duplicate := false
		for _, signature := range signatures {
			if sameMethodSignature(signature, method.Type) {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		ret = append(ret, v.Method(i).Interface())
		names[method.Name] = append(signatures, method.Type)
	}
	return ret
}

func methodReceiver(v reflect.Value) reflect.Value {
	if !v.IsValid() || v.Kind() != reflect.Struct {
		return v
	}
	if v.CanAddr() {
		return v.Addr()
	}
	ptr := reflect.New(v.Type())
	ptr.Elem().Set(v)
	return ptr
}

func makeMethodNames(v reflect.Value, skip map[string][]reflect.Type) map[string][]reflect.Type {
	if skip != nil {
		return skip
	}
	return make(map[string][]reflect.Type, v.NumMethod())
}

func materializeNilInterfaceModule(field reflect.Value) {
	if field.Kind() != reflect.Interface || field.IsNil() {
		return
	}
	dynamic := field.Elem()
	if dynamic.Kind() != reflect.Pointer || !dynamic.IsNil() {
		return
	}
	if field.CanSet() {
		field.Set(reflect.New(dynamic.Type().Elem()))
		return
	}
	for i := range field.Type().NumMethod() {
		if field.Type().Method(i).PkgPath == "" {
			panic(errWith(ErrBadArgument, "cannot materialize nil dynamic module %v", field.Type()))
		}
	}
}

type _MethodDiscovery struct {
	visitedTypes map[reflect.Type]bool
	ret          []any
}

func (d *_MethodDiscovery) extend(v reflect.Value, skip map[string][]reflect.Type) {
	d.extendWithOuter(v, skip, nil)
}

func (d *_MethodDiscovery) extendInterface(v reflect.Value, skip map[string][]reflect.Type) {
	d.extend(methodReceiver(v.Elem()), skip)
}

func (d *_MethodDiscovery) extendStruct(v reflect.Value, t reflect.Type, names map[string][]reflect.Type) {
	if t.Kind() != reflect.Struct {
		return
	}
	for i := range t.NumField() {
		field := t.Field(i)
		fieldType := field.Type
		isModuleField := fieldType.Implements(isModuleType)
		if !isModuleField && field.PkgPath == "" {
			isModuleField = isModuleFieldType(fieldType)
		}
		if !isModuleField {
			continue
		}
		var skip map[string][]reflect.Type
		if field.Anonymous {
			skip = names
		}
		fieldValue := v.Field(i)
		if field.Anonymous {
			materializeNilInterfaceModule(fieldValue)
		}
		if field.PkgPath != "" {
			if field.Anonymous &&
				(fieldValue.Kind() == reflect.Pointer || fieldValue.Kind() == reflect.Interface) &&
				fieldValue.IsNil() {
				for j := range field.Type.NumMethod() {
					if field.Type.Method(j).PkgPath == "" {
						panic(errWith(ErrBadArgument, "cannot materialize nil unexported anonymous module %v", field.Type))
					}
				}
			}
			continue
		}
		if field.Anonymous && fieldValue.Kind() == reflect.Pointer && fieldValue.IsNil() && fieldValue.CanSet() {
			// Keep promoted methods bound to the original receiver.
			fieldValue.Set(reflect.New(fieldValue.Type().Elem()))
		}
		d.extend(methodReceiver(fieldValue), skip)
	}
}

func (d *_MethodDiscovery) extendPointerChain(
	v reflect.Value,
	t reflect.Type,
	names map[string][]reflect.Type,
	outerType reflect.Type,
) {
	base := t
	for base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	endsInInterface := base.Kind() == reflect.Interface

	for t.Kind() == reflect.Pointer {
		t = t.Elem()
		if v.IsNil() {
			if endsInInterface {
				panic(errWith(ErrBadArgument, "nil pointer to interface %v", outerType))
			}
			v = reflect.New(t).Elem()
		} else {
			v = v.Elem()
		}
		if v.Kind() == reflect.Pointer && v.IsNil() {
			if endsInInterface {
				panic(errWith(ErrBadArgument, "nil pointer to interface %v", outerType))
			}
			v = reflect.New(v.Type().Elem())
		}
		if t.Kind() == reflect.Pointer {
			collected := collectMethods(v, names)
			visitType := methodVisitType(v.Type())
			if !d.visitedTypes[visitType] {
				d.visitedTypes[visitType] = true
				d.ret = append(d.ret, collected...)
			}
			continue
		}
		if t.Kind() == reflect.Interface {
			if v.IsNil() {
				panic(errWith(ErrBadArgument, "nil pointer to interface %v", outerType))
			}
			d.extendInterface(v, names)
			return
		}
	}
	d.extendStruct(v, t, names)
}

func hasNilPointerToInterface(v reflect.Value, t reflect.Type) bool {
	for {
		if t.Kind() == reflect.Interface {
			return v.IsNil()
		}
		if t.Kind() != reflect.Pointer {
			return false
		}
		if v.IsNil() {
			base := t
			for base.Kind() == reflect.Pointer {
				base = base.Elem()
			}
			return base.Kind() == reflect.Interface
		}
		v = v.Elem()
		t = t.Elem()
	}
}

func (d *_MethodDiscovery) extendWithOuter(
	v reflect.Value,
	skip map[string][]reflect.Type,
	outerType reflect.Type,
) {
	if !v.IsValid() {
		panic(errWith(ErrBadArgument, "invalid value"))
	}
	if v.Kind() == reflect.Interface {
		if v.IsNil() {
			if outerType != nil {
				panic(errWith(ErrBadArgument, "nil pointer to interface %v", outerType))
			}
			panic(errWith(ErrBadArgument, "invalid value: nil interface %v", v.Type()))
		}
		d.extendInterface(v, skip)
		return
	}

	t := v.Type()
	validateFiniteMethodsPointerChain(t)
	if hasNilPointerToInterface(v, t) {
		if outerType == nil {
			outerType = t
		}
		panic(errWith(ErrBadArgument, "nil pointer to interface %v", outerType))
	}
	visitType := methodVisitType(t)
	if d.visitedTypes[visitType] {
		return
	}
	d.visitedTypes[visitType] = true
	if outerType == nil {
		outerType = t
	}
	if t.Kind() == reflect.Pointer && v.IsNil() {
		base := t
		for base.Kind() == reflect.Pointer {
			base = base.Elem()
		}
		if base.Kind() == reflect.Interface {
			panic(errWith(ErrBadArgument, "nil pointer to interface %v", outerType))
		}
		v = reflect.New(t.Elem())
	}

	names := makeMethodNames(v, skip)
	d.ret = append(d.ret, collectMethods(v, names)...)
	d.extendPointerChain(v, t, names, outerType)
}

func Methods(objects ...any) (ret []any) {
	for _, object := range objects {
		discovery := &_MethodDiscovery{
			visitedTypes: make(map[reflect.Type]bool),
		}
		discovery.extend(methodReceiver(reflect.ValueOf(object)), nil)
		ret = append(ret, discovery.ret...)
	}
	return
}
