package dscope

import (
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
)

const TheoryOfLazyInitialization = `
dscope lazy initialization theory:
- Providers evaluate at most once per initializer instance; results are cached.
- Construction is cheap: Fork validates and analyzes the dependency graph but
  never executes a provider; values come into existence on first access, so
  startup and tests pay only for the values actually touched.
- Scopes are safe for concurrent access: when several goroutines resolve the
  same value simultaneously, the provider still runs only once.
- Pointer definitions are copied while preserving their declared reflected type,
  including zero and nil interface values.
- A provider panic must NOT be cached as a permanent failure state.
  Subsequent accesses re-invoke the provider to reproduce the original error.
- A provider that recursively resolves a value being evaluated by the same
  goroutine panics with ErrDependencyLoop instead of deadlocking. Other
  goroutines still wait for the single in-flight evaluation.
`

type _EvaluationState struct {
	active sync.Map // goroutine ID -> struct{}
}

func (s *_EvaluationState) leave(gid uint64) {
	s.active.Delete(gid)
}

func (s *_EvaluationState) enter(gid uint64) bool {
	_, loaded := s.active.LoadOrStore(gid, struct{}{})
	return !loaded
}

type _Initializer struct {
	Def    any
	result any
	// state publishes the result, tracks evaluation locking/contention, and
	// records whether result holds multiple outputs.
	state        atomic.Uint32
	DefIsPointer bool
	// resetSource and resetChain describe reset states still to apply.
	// The chain is ordered from the lowest reset layer to the highest.
	resetSource *_Initializer
	resetChain  []*_ResetState
	// evaluation is shared by reset initializers so recursive evaluation
	// through Reset is detected as the same provider evaluation.
	evaluation atomic.Pointer[_EvaluationState]
}

const (
	initializerStateDone uint32 = 1 << iota
	initializerStateMulti
	initializerStateLocked
	initializerStateWaiters
)

var (
	initWaitMu  sync.Mutex
	initWaiters = make(map[*_Initializer]chan struct{})
)

type _MultiResult struct {
	vals   []reflect.Value
	ifaces []any
}

func currentGoroutineID() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	const prefix = "goroutine "
	if n <= len(prefix) {
		return 0
	}
	var id uint64
	for _, c := range buf[len(prefix):n] {
		if c < '0' || c > '9' {
			break
		}
		id = id*10 + uint64(c-'0')
	}
	return id
}

func (i *_Initializer) evaluationGroup() *_EvaluationState {
	if s := i.evaluation.Load(); s != nil {
		return s
	}
	created := new(_EvaluationState)
	if i.evaluation.CompareAndSwap(nil, created) {
		return created
	}
	return i.evaluation.Load()
}

func initInitializer(i *_Initializer, def any, isPointer bool) {
	i.Def = def
	i.DefIsPointer = isPointer
	if !isPointer {
		return
	}
	definitionValue := reflect.ValueOf(def).Elem()
	if definitionValue.Kind() == reflect.Interface {
		var copiedValue reflect.Value
		var iface any
		if definitionValue.IsNil() {
			copiedValue = reflect.Zero(definitionValue.Type())
		} else {
			copiedValue = definitionValue.Elem().Convert(definitionValue.Type())
			iface = copiedValue.Interface()
		}
		i.result = &_MultiResult{
			vals:   []reflect.Value{copiedValue},
			ifaces: []any{iface},
		}
		i.state.Store(initializerStateDone | initializerStateMulti)
		return
	}
	i.result = definitionValue.Interface()
	i.state.Store(initializerStateDone)
}

// reset makes the initializer re-evaluate Values.
func (s *_Initializer) reset() *_Initializer {
	if s.DefIsPointer {
		return s
	}
	fresh := &_Initializer{
		Def:          s.Def,
		DefIsPointer: s.DefIsPointer,
	}
	fresh.evaluation.Store(s.evaluationGroup())
	return fresh
}

func (i *_Initializer) releaseWaiters() {
	initWaitMu.Lock()
	ch := initWaiters[i]
	delete(initWaiters, i)
	initWaitMu.Unlock()
	if ch != nil {
		close(ch)
	}
}

func (i *_Initializer) waitEvaluation() {
	initWaitMu.Lock()
	s := i.state.Load()
	if s&initializerStateDone != 0 || s == 0 {
		initWaitMu.Unlock()
		return
	}
	ch, existed := initWaiters[i]
	if !existed {
		ch = make(chan struct{})
		initWaiters[i] = ch
	}
	if s&initializerStateWaiters == 0 {
		if !i.state.CompareAndSwap(s, s|initializerStateWaiters) {
			if !existed {
				delete(initWaiters, i)
			}
			initWaitMu.Unlock()
			return
		}
	}
	initWaitMu.Unlock()
	<-ch
}

func (i *_Initializer) runProvider(scope Scope) {
	completed := false
	defer func() {
		if !completed {
			if prev := i.state.Swap(0); prev&initializerStateWaiters != 0 {
				i.releaseWaiters()
			}
		}
	}()

	vals := scope.call(reflect.ValueOf(i.Def))
	finalState := initializerStateDone
	if len(vals) == 1 && vals[0].Kind() != reflect.Interface {
		i.result = vals[0].Interface()
	} else {
		ifaces := make([]any, len(vals))
		for j, vj := range vals {
			if vj.Kind() != reflect.Interface || !vj.IsNil() {
				ifaces[j] = vj.Interface()
			}
		}
		finalState |= initializerStateMulti
		i.result = &_MultiResult{
			vals:   vals,
			ifaces: ifaces,
		}
	}
	completed = true
	if prev := i.state.Swap(finalState); prev&initializerStateWaiters != 0 {
		i.releaseWaiters()
	}
}

func (i *_Initializer) evaluate(scope Scope) {
	gid := currentGoroutineID()
	var evaluation *_EvaluationState
	for {
		s := i.state.Load()
		if s&initializerStateDone != 0 {
			return
		}
		if evaluation == nil {
			evaluation = i.evaluationGroup()
		}
		if gid != 0 {
			if !evaluation.enter(gid) {
				panic(errWith(ErrDependencyLoop, "provider recursively evaluates its own result"))
			}
			if s == 0 && i.state.CompareAndSwap(0, initializerStateLocked) {
				defer evaluation.leave(gid)
				i.runProvider(scope)
				return
			}
			evaluation.leave(gid)
		} else if s == 0 && i.state.CompareAndSwap(0, initializerStateLocked) {
			i.runProvider(scope)
			return
		}
		i.waitEvaluation()
	}
}

func withResetChain(init *_Initializer, chain []*_ResetState) *_Initializer {
	if init == nil || init.DefIsPointer || len(chain) == 0 {
		return init
	}
	source := init
	existing := init.resetChain
	if init.resetSource != nil {
		source = init.resetSource
	}
	combined := make([]*_ResetState, 0, len(existing)+len(chain))
	for _, states := range [][]*_ResetState{existing, chain} {
		for _, state := range states {
			if state != nil {
				combined = append(combined, state)
			}
		}
	}
	current := source
	folded := 0
	for folded < len(combined) {
		cache := combined[folded].cache.Load()
		if cache == nil {
			break
		}
		pair, ok := cache.Load(current)
		if !ok {
			break
		}
		current = pair.(*_initPair).fresh
		folded++
	}
	if folded == len(combined) {
		return &_Initializer{
			Def:          current.Def,
			DefIsPointer: current.DefIsPointer,
			resetSource:  current,
		}
	}
	pending := combined[folded:]
	if len(pending) > 1 {
		flat := make([]*_ResetState, 0, len(pending))
		for _, state := range pending {
			if state.group != nil {
				flat = append(flat, state.group...)
			} else {
				flat = append(flat, state)
			}
		}
		pending = []*_ResetState{{group: flat}}
	}
	return &_Initializer{
		Def:          current.Def,
		DefIsPointer: current.DefIsPointer,
		resetSource:  current,
		resetChain:   pending,
	}
}

func resolveResetState(state *_ResetState, current *_Initializer) *_Initializer {
	if state.group != nil {
		cache := state.resetCache()
		if pair, ok := cache.Load(current); ok {
			return pair.(*_initPair).fresh
		}
		fresh := current
		for _, nested := range state.group {
			fresh = resolveResetState(nested, fresh)
		}
		actual, _ := cache.LoadOrStore(current, &_initPair{
			key: current, fresh: fresh, id: -1,
		})
		return actual.(*_initPair).fresh
	}
	cache := state.resetCache()
	if pair, ok := cache.Load(current); ok {
		return pair.(*_initPair).fresh
	}
	fresh := current.reset()
	actual, _ := cache.LoadOrStore(current, &_initPair{
		key: current, fresh: fresh, id: -1,
	})
	return actual.(*_initPair).fresh
}

func (i *_Initializer) resolved() *_Initializer {
	if i.resetSource == nil {
		return i
	}
	current := i.resetSource.resolved()
	for _, state := range i.resetChain {
		current = resolveResetState(state, current)
	}
	return current
}

func (i *_Initializer) get(scope Scope, v _Value) reflect.Value {
	i = i.resolved()
	state := i.state.Load()
	if state&initializerStateDone == 0 {
		i.evaluate(scope)
		state = i.state.Load()
	}
	if state&initializerStateMulti == 0 {
		return reflect.ValueOf(i.result)
	}
	return i.result.(*_MultiResult).vals[v.typeInfo.Position]
}

func (i *_Initializer) getIface(scope Scope, v _Value) any {
	i = i.resolved()
	state := i.state.Load()
	if state&initializerStateDone == 0 {
		i.evaluate(scope)
		state = i.state.Load()
	}
	if state&initializerStateMulti == 0 {
		return i.result
	}
	return i.result.(*_MultiResult).ifaces[v.typeInfo.Position]
}
