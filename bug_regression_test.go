package dscope

import (
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
)

func TestBugRegressionBoundaries(t *testing.T) {
	t.Run("reset keeps multi outputs apart", func(t *testing.T) {
		type Config int
		type A int
		type B int
		var calls atomic.Int64
		scope := New(
			func() Config { return 1 },
			func(c Config) (A, B) {
				calls.Add(1)
				return A(c), B(c * 2)
			},
		)
		reset := scope.Reset()
		if got := reset.Get[A](); got != 1 {
			t.Fatalf("A = %d, want 1", got)
		}
		if got := reset.Get[B](); got != 2 {
			t.Fatalf("B = %d, want 2", got)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("provider calls = %d, want 1", got)
		}
	})

	t.Run("nil interface pointer stays immutable", func(t *testing.T) {
		type I interface{ M() }
		var value I
		scope := New(&value)
		got := scope.GetType(reflect.TypeFor[I]())
		if !got.IsValid() || got.Type() != reflect.TypeFor[I]() || !got.IsNil() {
			t.Fatalf("got %v, want nil %v", got, reflect.TypeFor[I]())
		}
		if got.CanSet() || got.CanAddr() {
			t.Fatal("returned value is mutable")
		}
	})

	t.Run("concurrent panic retry", func(t *testing.T) {
		type Foo int
		var calls atomic.Int64
		scope := New(func() Foo {
			calls.Add(1)
			panic("retry")
		})
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() {
					if recover() == nil {
						t.Error("expected panic")
					}
				}()
				scope.Get[Foo]()
			}()
		}
		wg.Wait()
		if calls.Load() == 0 {
			t.Fatal("provider was not called")
		}
	})

	t.Run("invalid inject target", func(t *testing.T) {
		defer func() {
			p := recover()
			if p == nil {
				t.Fatal("expected panic")
			}
			if err, ok := p.(error); !ok || !errors.Is(err, ErrBadArgument) {
				t.Fatalf("got %T %v", p, p)
			}
		}()
		New().InjectStruct(42)
	})
}

func TestBugRegressionFlattenPartialResetStaysLazy(t *testing.T) {
	type Config int
	type Service int
	scope := New(
		func() Config { return 1 },
		func(c Config) Service { return Service(c) },
	)
	child := scope.Fork(func() Config { return 2 })
	reset := child.values.extra.reset
	if reset == nil {
		t.Fatal("missing partial reset state")
	}
	_ = child.values.flatten()
	cache := reset.cache.Load()
	if cache != nil {
		n := 0
		cache.Range(func(_, _ any) bool {
			n++
			return true
		})
		if n != 0 {
			t.Fatalf("flatten materialized %d fresh initializers", n)
		}
	}
	if got := child.Get[Service](); got != 2 {
		t.Fatalf("Service = %d, want 2", got)
	}
}

func TestBugRegressionAlternatingOverridesStayBounded(t *testing.T) {
	type A int
	type B int
	type C int
	type D int
	scope := New(
		func() A { return 1 },
		func() B { return 2 },
		func(a A) C { return C(a) },
		func(b B) D { return D(b) },
	)
	child := scope
	for i := range stackHeightLimit + 4 {
		if i%2 == 0 {
			child = child.Fork(func() A { return 2 })
		} else {
			child = child.Fork(func() B { return 3 })
		}
	}
	if child.values.Height > stackHeightLimit+2 {
		t.Fatalf("stack height grew to %d", child.values.Height)
	}
	if got := child.Get[C](); got != 2 {
		t.Fatalf("C = %d, want 2", got)
	}
	if got := child.Get[D](); got != 3 {
		t.Fatalf("D = %d, want 3", got)
	}
}

func TestBugRegressionAlternatingOverridesAfterResetStayBounded(t *testing.T) {
	type A int
	type B int
	type C int
	type D int
	scope := New(
		func() A { return 1 },
		func() B { return 2 },
		func(a A) C { return C(a) },
		func(b B) D { return D(b) },
	).Reset()
	child := scope
	for i := range stackHeightLimit + 4 {
		if i%2 == 0 {
			child = child.Fork(func() A { return 2 })
		} else {
			child = child.Fork(func() B { return 3 })
		}
	}
	if child.values.Height > stackHeightLimit+2 {
		t.Fatalf("stack height grew to %d", child.values.Height)
	}
	if got := child.Get[C](); got != 2 {
		t.Fatalf("C = %d, want 2", got)
	}
	if got := child.Get[D](); got != 3 {
		t.Fatalf("D = %d, want 3", got)
	}
}

func TestBugRegressionMixedOverridesStayBounded(t *testing.T) {
	type A int
	type X int
	type C int
	scope := New(
		func() A { return 1 },
		func(a A) C { return C(a) },
	)
	child := scope
	for i := range stackHeightLimit + 4 {
		if i%2 == 0 {
			child = child.Fork(func() A { return 2 })
		} else {
			child = child.Fork(func() X { return 3 })
		}
	}
	if child.values.Height > stackHeightLimit+2 {
		t.Fatalf("stack height grew to %d", child.values.Height)
	}
	if got := child.Get[C](); got != 2 {
		t.Fatalf("C = %d, want 2", got)
	}
}

func TestBugRegressionDeferredResetChainSharesProvider(t *testing.T) {
	type A int
	type B int
	type C int
	type D int
	var calls atomic.Int64
	scope := New(
		func() A { return 1 },
		func() B { return 2 },
		func(a A, b B) (C, D) {
			calls.Add(1)
			return C(a), D(b)
		},
	)
	if got := scope.Get[C](); got != 1 {
		t.Fatalf("base C = %d, want 1", got)
	}
	if got := scope.Get[D](); got != 2 {
		t.Fatalf("base D = %d, want 2", got)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("base provider calls = %d, want 1", got)
	}

	child := scope.Reset()
	for i := range stackHeightLimit + 4 {
		if i%2 == 0 {
			child = child.Fork(func() A { return 2 })
		} else {
			child = child.Fork(func() B { return 3 })
		}
	}
	_ = child.values.flatten()
	if got := calls.Load(); got != 1 {
		t.Fatalf("provider calls after flatten = %d, want 1", got)
	}
	before := calls.Load()

	if got := child.Get[C](); got != 2 {
		t.Fatalf("child C = %d, want 2", got)
	}
	if got := child.Get[D](); got != 3 {
		t.Fatalf("child D = %d, want 3", got)
	}
	if got := calls.Load(); got != before+1 {
		t.Fatalf("provider calls = %d, want %d", got, before+1)
	}
	if got := scope.Get[C](); got != 1 {
		t.Fatalf("base C after child = %d, want 1", got)
	}
	if got := scope.Get[D](); got != 2 {
		t.Fatalf("base D after child = %d, want 2", got)
	}
	if got := calls.Load(); got != before+1 {
		t.Fatalf("provider calls after base reads = %d, want %d", got, before+1)
	}
}

func TestBugRegressionLargePartialResetFlattenStaysLazy(t *testing.T) {
	type Config int
	type Service int
	defs := []any{
		func() Config { return 1 },
		func(c Config) Service { return Service(c) },
	}
	for i := range 62 {
		typ := reflect.StructOf([]reflect.StructField{{
			Name: "F" + string(rune(0x410+i)),
			Type: reflect.TypeFor[int](),
		}})
		defs = append(defs, reflect.MakeFunc(
			reflect.FuncOf(nil, []reflect.Type{typ}, false),
			func([]reflect.Value) []reflect.Value {
				return []reflect.Value{reflect.Zero(typ)}
			},
		).Interface())
	}
	scope := New(defs...)
	child := scope.Fork(func() Config { return 2 })
	reset := child.values.extra.reset
	if reset == nil {
		t.Fatal("missing partial reset state")
	}
	flat := child.values.flatten()
	if cache := reset.cache.Load(); cache != nil {
		n := 0
		cache.Range(func(_, _ any) bool {
			n++
			return true
		})
		if n != 0 {
			t.Fatalf("flatten materialized %d fresh initializers", n)
		}
	}
	flatScope := Scope{values: flat, signature: child.signature}
	if got := flatScope.Get[Service](); got != 2 {
		t.Fatalf("Service = %d, want 2", got)
	}
}

func TestBugRegressionDeferredResetChainConcurrent(t *testing.T) {
	type A int
	type B int
	type C int
	type D int
	var calls atomic.Int64
	scope := New(
		func() A { return 1 },
		func() B { return 2 },
		func(a A, b B) (C, D) {
			calls.Add(1)
			return C(a), D(b)
		},
	)
	child := scope.Fork(
		func() A { return 2 },
		func() B { return 4 },
	)
	flatScope := Scope{values: child.values.flatten(), signature: child.signature}
	if got := calls.Load(); got != 0 {
		t.Fatalf("provider calls after flatten = %d, want 0", got)
	}

	const goroutines = 16
	var wg sync.WaitGroup
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := flatScope.Get[C](); got != 2 {
				t.Errorf("C = %d, want 2", got)
			}
			if got := flatScope.Get[D](); got != 4 {
				t.Errorf("D = %d, want 4", got)
			}
		}()
	}
	wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("provider calls = %d, want 1", got)
	}
}

func TestBugRegressionDeferredResetChainStaysBounded(t *testing.T) {
	type A int
	type B int
	type C int
	type D int
	scope := New(
		func() A { return 1 },
		func() B { return 2 },
		func(a A) C { return C(a) },
		func(b B) D { return D(b) },
	).Reset()
	child := scope
	for i := range 4 * stackHeightLimit {
		if i%2 == 0 {
			child = child.Fork(func() A { return 2 })
		} else {
			child = child.Fork(func() B { return 3 })
		}
	}
	flat := Scope{values: child.values.flatten(), signature: child.signature}
	value, ok := flat.values.Load(getTypeID(reflect.TypeFor[C]()))
	if !ok {
		t.Fatal("C not found")
	}
	if n := len(value.initializer.resetChain); n > stackHeightLimit+2 {
		t.Fatalf("reset chain length = %d, want at most %d", n, stackHeightLimit+2)
	}
}

func TestBugRegressionDeferredResetChainPreservesCachedValues(t *testing.T) {
	var calls atomic.Int64
	scope := New(func() int {
		return int(calls.Add(1))
	})
	if got := scope.Get[int](); got != 1 {
		t.Fatalf("base = %d, want 1", got)
	}
	r1 := scope.Reset()
	if got := r1.Get[int](); got != 2 {
		t.Fatalf("r1 = %d, want 2", got)
	}
	r2 := r1.Reset()
	if got := r2.Get[int](); got != 3 {
		t.Fatalf("r2 = %d, want 3", got)
	}

	child := r2.Fork(func() string { return "x" })
	flat := Scope{values: child.values.flatten(), signature: child.signature}
	if got := flat.Get[int](); got != 3 {
		t.Fatalf("flattened child = %d, want cached value 3", got)
	}
}

func TestBugRegressionResetForkBranchesStayConsistent(t *testing.T) {
	type A int
	type B int
	type C int
	scope := New(
		func() A { return 1 },
		func(a A) B { return B(a) },
		func(b B) C { return C(b) },
	)
	type branch struct {
		id     int
		scope  Scope
		expect A
	}
	current := A(1)
	branches := []branch{{id: 0, scope: scope, expect: current}}
	next := A(2)
	for i := range 40 {
		switch i % 4 {
		case 0:
			value := next
			next++
			current = value
			scope = scope.Fork(func() A { return value })
		case 1:
			scope = scope.Fork(func() string { return "x" })
		case 2:
			scope = scope.Reset()
		case 3:
			scope = Scope{values: scope.values.flatten(), signature: scope.signature}
		}
		branches = append(branches, branch{id: i + 1, scope: scope, expect: current})
		for _, item := range branches {
			if got := item.scope.Get[A](); got != item.expect {
				t.Fatalf("operation %d branch %d: A = %d, want %d", i, item.id, got, item.expect)
			}
			if got := item.scope.Get[B](); got != B(item.expect) {
				t.Fatalf("operation %d branch %d: B = %d, want %d", i, item.id, got, item.expect)
			}
			if got := item.scope.Get[C](); got != C(item.expect) {
				t.Fatalf("operation %d branch %d: C = %d, want %d", i, item.id, got, item.expect)
			}
		}
	}
}

func TestBugRegressionDynamicBuiltinDependenciesReset(t *testing.T) {
	type A int
	type B int
	var calls atomic.Int64
	scope := New(
		func() A { return 1 },
		func(a A, reset Reset) B {
			calls.Add(1)
			_ = reset
			return B(a)
		},
	)
	if got := scope.Get[B](); got != 1 {
		t.Fatalf("base B = %d, want 1", got)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("base calls = %d, want 1", got)
	}
	child := scope.Fork(func() A { return 2 })
	if got := child.Get[B](); got != 2 {
		t.Fatalf("child B = %d, want 2", got)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls after override = %d, want 2", got)
	}
	if got := scope.Get[B](); got != 1 {
		t.Fatalf("base B after child = %d, want 1", got)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls after base read = %d, want 2", got)
	}
}

func TestBugRegressionDynamicBuiltinDependenciesResetOnNewDef(t *testing.T) {
	type A int
	type B int
	type X int
	var calls atomic.Int64
	scope := New(
		func() A { return 1 },
		func(a A, reset Reset) B {
			calls.Add(1)
			_ = reset
			return B(a)
		},
	)
	if got := scope.Get[B](); got != 1 {
		t.Fatalf("base B = %d, want 1", got)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("base calls = %d, want 1", got)
	}
	child := scope.Fork(func() X { return 3 })
	if got := child.Get[B](); got != 1 {
		t.Fatalf("child B = %d, want 1 after recompute", got)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls after new definition = %d, want 2", got)
	}
}

func TestBugRegressionForkAboveLazyResetKeepsResetSemantics(t *testing.T) {
	type Config int
	type Service int
	type Other int
	var otherCalls atomic.Int64
	base := New(
		func() Config { return 1 },
		func(c Config) Service { return Service(c) },
		func() Other { return Other(otherCalls.Add(1)) },
	)
	child := base.Fork(func() Config { return 2 })
	if got := child.Get[Other](); got != 1 {
		t.Fatalf("base Other = %d, want 1", got)
	}
	reset := child.Reset()
	forked := reset.Fork(
		func() string { return "x" },
		func() bool { return true },
	)
	if got := forked.Get[Other](); got != 2 {
		t.Fatalf("Other after reset and fork = %d, want 2", got)
	}
}

func TestBugRegressionFlattenResetChainSharesFirstEvaluation(t *testing.T) {
	var calls atomic.Int64
	base := New(func() int {
		return int(calls.Add(1))
	})
	if got := base.Get[int](); got != 1 {
		t.Fatalf("base = %d, want 1", got)
	}
	r1 := base.Reset()
	r2 := r1.Reset()
	flat := Scope{values: r2.values.flatten(), signature: r2.signature}
	if got := flat.Get[int](); got != 2 {
		t.Fatalf("flat = %d, want 2", got)
	}
	if got := r2.Get[int](); got != 2 {
		t.Fatalf("r2 after flat = %d, want cached 2", got)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("provider calls = %d, want 2", got)
	}
}

func TestBugRegressionFlattenAbovePartialResetKeepsLatestOverride(t *testing.T) {
	type Config int
	type Service int
	type X int
	scope := New(
		func() Config { return 1 },
		func(c Config) Service { return Service(c) },
		func() X { return 0 },
	)
	child := scope.Fork(func() Config { return 2 })
	for i := 1; i < stackHeightLimit; i++ {
		value := X(i)
		child = child.Fork(func() X { return value })
	}
	child = child.Fork(func() string { return "trigger" })
	if got := child.Get[X](); got != X(stackHeightLimit-1) {
		t.Fatalf("X = %d, want %d", got, stackHeightLimit-1)
	}
	if got := child.Get[Service](); got != 2 {
		t.Fatalf("Service = %d, want 2", got)
	}
}
