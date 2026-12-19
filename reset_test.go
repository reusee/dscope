package dscope

import (
	"reflect"
	"sync/atomic"
	"testing"
)

func TestResetRecomputesValues(t *testing.T) {
	var counter int64
	scope := New(func() int {
		return int(atomic.AddInt64(&counter, 1))
	})

	if v := scope.Get[int](); v != 1 {
		t.Fatalf("expected 1, got %d", v)
	}
	if v := scope.Get[int](); v != 1 {
		t.Fatalf("expected cached 1, got %d", v)
	}

	r := scope.Reset()
	if v := r.Get[int](); v != 2 {
		t.Fatalf("expected 2 after reset, got %d", v)
	}
	if v := r.Get[int](); v != 2 {
		t.Fatalf("expected cached 2, got %d", v)
	}
	if v := scope.Get[int](); v != 1 {
		t.Fatalf("original affected: expected 1, got %d", v)
	}

	// Assign from a reset scope resolves through the same fresh initializers.
	var assigned int
	r.Assign(&assigned)
	if assigned != 2 {
		t.Fatalf("expected 2 from Assign, got %d", assigned)
	}
}

func TestResetLazy(t *testing.T) {
	var fooCounter, barCounter int64
	scope := New(
		func() int {
			return int(atomic.AddInt64(&fooCounter, 1))
		},
		func() string {
			_ = atomic.AddInt64(&barCounter, 1)
			return "bar"
		},
	)

	_ = scope.Get[int]()
	if fooCounter != 1 || barCounter != 0 {
		t.Fatalf("foo=%d, bar=%d", fooCounter, barCounter)
	}

	r := scope.Reset()
	_ = r.Get[int]()
	if fooCounter != 2 {
		t.Fatalf("expected foo 2, got %d", fooCounter)
	}
	if barCounter != 0 {
		t.Fatalf("bar should not be evaluated: %d", barCounter)
	}

	_ = r.Get[string]()
	if barCounter != 1 {
		t.Fatalf("expected bar 1, got %d", barCounter)
	}
}

func TestResetChain(t *testing.T) {
	var counter int64
	scope := New(func() int {
		return int(atomic.AddInt64(&counter, 1))
	})

	_ = scope.Get[int]() // 1
	r1 := scope.Reset()
	_ = r1.Get[int]() // 2
	r2 := r1.Reset()
	_ = r2.Get[int]() // 3

	if v := scope.Get[int](); v != 1 {
		t.Fatalf("expected 1, got %d", v)
	}
	if v := r1.Get[int](); v != 2 {
		t.Fatalf("expected 2, got %d", v)
	}
	if v := r2.Get[int](); v != 3 {
		t.Fatalf("expected 3, got %d", v)
	}
}

func TestResetFork(t *testing.T) {
	var counter int64
	scope := New(func() int {
		return int(atomic.AddInt64(&counter, 1))
	})
	_ = scope.Get[int]() // 1

	r := scope.Reset()
	child := r.Fork(func() string {
		return "hello"
	})

	if v := child.Get[int](); v != 2 {
		t.Fatalf("expected 2, got %d", v)
	}
	if v := child.Get[string](); v != "hello" {
		t.Fatalf("expected hello, got %s", v)
	}
	if v := scope.Get[int](); v != 1 {
		t.Fatalf("original affected: expected 1, got %d", v)
	}
}

func TestResetAbovePartialResetFlatten(t *testing.T) {
	type Config int
	type Service int
	var configCalls, serviceCalls int
	base := New(
		func() Config {
			configCalls++
			return Config(configCalls)
		},
		func(c Config) Service {
			serviceCalls++
			return Service(c)
		},
	)
	child := base.Fork(func() Config {
		configCalls++
		return 10
	})
	if got := child.Get[Service](); got != 10 {
		t.Fatalf("child Service = %d, want 10", got)
	}
	if configCalls != 1 || serviceCalls != 1 {
		t.Fatalf("initial calls = (%d, %d), want (1, 1)", configCalls, serviceCalls)
	}

	reset := child.Reset()
	forked := reset.Fork(
		func() string { return "x" },
		func() bool { return true },
	)
	if got := forked.Get[Service](); got != 10 {
		t.Fatalf("forked Service = %d, want 10", got)
	}
	if configCalls != 2 || serviceCalls != 2 {
		t.Fatalf("calls after reset and fork = (%d, %d), want (2, 2)", configCalls, serviceCalls)
	}
}

func TestForkResetLayerIsLazy(t *testing.T) {
	type (
		Config  int
		Service int
	)
	scope := New(
		func() Config { return 1 },
		func(c Config) Service { return Service(c) },
	)
	child := scope.Fork(func() Config { return 2 })

	layer := child.values
	if layer == nil || layer.extra == nil || layer.extra.reset == nil || layer.extra.reset.base != nil {
		t.Fatal("fork did not install a partial reset layer")
	}
	count := func() int {
		cache := layer.extra.reset.cache.Load()
		if cache == nil {
			return 0
		}
		n := 0
		cache.Range(func(_, _ any) bool {
			n++
			return true
		})
		return n
	}
	if n := count(); n != 0 {
		t.Fatalf("reset layer holds %d initializers before any access", n)
	}

	if v := child.Get[Service](); v != 2 {
		t.Fatalf("expected 2, got %d", v)
	}
	if n := count(); n != 1 {
		t.Fatalf("reset layer holds %d initializers after one access", n)
	}
}

func TestResetCacheStaysLazyAcrossForkAndAllTypes(t *testing.T) {
	type (
		Config    int
		Service   int
		ExtraType string
	)
	scope := New(
		func() Config { return 1 },
		func(c Config) Service { return Service(c) },
	)

	cacheLen := func(s Scope) int {
		if s.values == nil || s.values.extra == nil || s.values.extra.reset == nil {
			t.Fatal("missing reset state")
		}
		cache := s.values.extra.reset.cache.Load()
		if cache == nil {
			return 0
		}
		n := 0
		cache.Range(func(_, _ any) bool {
			n++
			return true
		})
		return n
	}

	resetScope := scope.Reset()
	for range resetScope.AllTypes() {
	}
	if n := cacheLen(resetScope); n != 0 {
		t.Fatalf("AllTypes on Reset scope populated %d fresh initializers, want 0", n)
	}

	child := scope.Fork(func() Config { return 2 })
	for range child.AllTypes() {
	}
	if n := cacheLen(child); n != 0 {
		t.Fatalf("AllTypes on partial-reset Fork scope populated %d fresh initializers, want 0", n)
	}

	grandchild := child.Fork(func(s Service) ExtraType {
		if s == 2 {
			return "two"
		}
		return "other"
	})
	if n := cacheLen(child); n != 0 {
		t.Fatalf("Fork on partial-reset scope populated %d fresh initializers before access, want 0", n)
	}

	if got := grandchild.Get[ExtraType](); got != "two" {
		t.Fatalf("grandchild ExtraType = %q, want %q", got, "two")
	}
}

func TestForkResetScopeStaysLazy(t *testing.T) {
	type Config int
	type Service int
	scope := New(
		func() Config { return 1 },
		func(c Config) Service { return Service(c) },
	)
	reset := scope.Reset()
	child := reset.Fork(func() string { return "child" })

	cache := reset.values.extra.reset.cache.Load()
	if cache != nil {
		n := 0
		cache.Range(func(_, _ any) bool {
			n++
			return true
		})
		if n != 0 {
			t.Fatalf("Fork materialized %d fresh initializers before access", n)
		}
	}
	if got := child.Get[Service](); got != 1 {
		t.Fatalf("got %d, want 1", got)
	}
}

func TestFlattenLazyResetStaysLazy(t *testing.T) {
	type Config int
	type Service int
	scope := New(
		func() Config { return 1 },
		func(c Config) Service { return Service(c) },
	)
	reset := scope.Reset()
	flat := reset.values.flatten()
	if flat == nil {
		t.Fatal("flatten returned nil")
	}
	_ = flat.flatten()

	cache := reset.values.extra.reset.cache.Load()
	if cache != nil {
		n := 0
		cache.Range(func(_, _ any) bool {
			n++
			return true
		})
		if n != 0 {
			t.Fatalf("repeated flatten materialized %d fresh initializers", n)
		}
	}
}

func TestFlattenResetForkStackBounded(t *testing.T) {
	type Config int
	type Service int
	scope := New(
		func() Config { return 1 },
		func(c Config) Service { return Service(c) },
	)
	child := scope.Reset().Fork(func() string { return "x" })
	for range stackHeightLimit + 4 {
		child = child.Fork(func() bool { return true })
	}
	if child.values.Height > stackHeightLimit+2 {
		t.Fatalf("stack height grew to %d after repeated forks on a reset scope", child.values.Height)
	}
}

func TestFlattenPartialResetAfterLazyResetStaysLazy(t *testing.T) {
	type Config int
	type Service int
	scope := New(
		func() Config { return 1 },
		func(c Config) Service { return Service(c) },
	)
	reset := scope.Reset()
	child := reset.Fork(func() Config { return 2 })
	_ = child.values.flatten()

	cache := reset.values.extra.reset.cache.Load()
	if cache != nil {
		n := 0
		cache.Range(func(_, _ any) bool {
			n++
			return true
		})
		if n != 0 {
			t.Fatalf("flatten materialized %d fresh initializers before access", n)
		}
	}
}

func TestFlattenPartialResetForkStackBounded(t *testing.T) {
	type Config int
	type Service int
	scope := New(
		func() Config { return 1 },
		func(c Config) Service { return Service(c) },
	)
	child := scope.Reset().Fork(func() Config { return 2 })
	for range stackHeightLimit + 4 {
		child = child.Fork(func() string { return "x" })
	}
	if child.values.Height > stackHeightLimit+2 {
		t.Fatalf("stack height grew to %d after repeated forks above a partial reset", child.values.Height)
	}
}

func TestFlattenRepeatedOverridesStackBounded(t *testing.T) {
	type Config int
	type Service int
	scope := New(
		func() Config { return 1 },
		func(c Config) Service { return Service(c) },
	)
	child := scope.Reset()
	for range stackHeightLimit + 4 {
		child = child.Fork(func() Config { return 2 })
	}
	if child.values.Height > stackHeightLimit+2 {
		t.Fatalf("stack height grew to %d after repeated overrides", child.values.Height)
	}
	if got := child.Get[Service](); got != 2 {
		t.Fatalf("got %d, want 2", got)
	}
}

func TestFlattenRepeatedOverridesTwoDefsStackBounded(t *testing.T) {
	type A int
	type B int
	type C int
	scope := New(
		func() A { return 1 },
		func() B { return 1 },
		func(a A, b B) C { return C(int(a) + int(b)) },
	)
	child := scope.Reset()
	for range stackHeightLimit + 4 {
		child = child.Fork(
			func() A { return 2 },
			func() B { return 2 },
		)
	}
	if child.values.Height > stackHeightLimit+2 {
		t.Fatalf("stack height grew to %d after repeated overrides", child.values.Height)
	}
	if got := child.Get[C](); got != 4 {
		t.Fatalf("got %d, want 4", got)
	}
}

func TestFlattenRepeatedMultiOutputOverridesStackBounded(t *testing.T) {
	type A int
	type B int
	type C int
	scope := New(
		func() (A, B) { return 1, 1 },
		func(a A, b B) C { return C(int(a) + int(b)) },
	)
	child := scope.Reset()
	for range stackHeightLimit + 4 {
		child = child.Fork(func() (A, B) { return 2, 2 })
	}
	if child.values.Height > stackHeightLimit+2 {
		t.Fatalf("stack height grew to %d after repeated multi-output overrides", child.values.Height)
	}
	if got := child.Get[C](); got != 4 {
		t.Fatalf("got %d, want 4", got)
	}
}

func TestForkGeneralDoesNotDropInheritedValue(t *testing.T) {
	type A int
	type B int
	type X int
	type C int
	scope := New(
		func() A { return 1 },
		func() B { return 10 },
		func() X { return 100 },
		func(a A, b B, x X) C { return C(int(a) + int(b) + int(x)) },
	)
	child := scope.Fork(func() (A, X) { return 2, 200 })
	grandchild := child.Fork(func() (A, B) { return 3, 30 })
	if got := grandchild.Get[X](); got != 200 {
		t.Fatalf("got %d, want 200", got)
	}
	if got := grandchild.Get[C](); got != 233 {
		t.Fatalf("got %d, want 233", got)
	}
}

// TestRefreshKeepsOutputsApart verifies that a scope which hands out fresh
// values answers with the output that was asked for. The outputs of one
// definition share one provider, so a reset layer keeps them apart by the
// requested output and not by the fresh provider it shares.
func TestRefreshKeepsOutputsApart(t *testing.T) {
	type (
		Config int
		A      int
		B      int
	)
	scope := New(
		func() Config { return 1 },
		func(c Config) (A, B) { return A(c), B(c * 2) },
	)

	reset := scope.Reset()
	if v := reset.Get[A](); v != 1 {
		t.Fatalf("expected A 1, got %d", v)
	}
	if v := reset.Get[B](); v != 2 {
		t.Fatalf("expected B 2, got %d", v)
	}

	child := scope.Fork(func() Config { return 3 })
	if v := child.Get[A](); v != 3 {
		t.Fatalf("expected A 3, got %d", v)
	}
	if v := child.Get[B](); v != 6 {
		t.Fatalf("expected B 6, got %d", v)
	}
}

func TestResetLayerKeepsMappingsApart(t *testing.T) {
	type (
		Config int
		A      int
		B      int
	)
	scope := New(
		func() Config { return 2 },
		func(c Config) A { return A(c) },
		func(c Config) B { return B(c * 3) },
	)
	reset := scope.Reset()

	for range 4 {
		if v := reset.Get[A](); v != 2 {
			t.Fatalf("expected A 2, got %d", v)
		}
		if v := reset.Get[B](); v != 6 {
			t.Fatalf("expected B 6, got %d", v)
		}
	}

	// The layer holds one fresh value for each refreshed type, and no more.
	cache := reset.values.extra.reset.cache.Load()
	if cache == nil {
		t.Fatal("reset layer created no cache")
	}
	n := 0
	cache.Range(func(_, _ any) bool {
		n++
		return true
	})
	if n != 3 {
		t.Fatalf("reset layer holds %d fresh values, want 3", n)
	}
}

func TestResetDependencyChain(t *testing.T) {
	var intCounter, stringCounter int64
	scope := New(
		func() int {
			return int(atomic.AddInt64(&intCounter, 1))
		},
		func(i int) string {
			c := atomic.AddInt64(&stringCounter, 1)
			return string(rune('A'-1+c)) + string(rune('0'+i))
		},
	)

	if s := scope.Get[string](); s != "A1" {
		t.Fatalf("expected A1, got %s", s)
	}

	r := scope.Reset()
	if s := r.Get[string](); s != "B2" {
		t.Fatalf("expected B2, got %s", s)
	}
	if intCounter != 2 {
		t.Fatalf("expected intCounter 2, got %d", intCounter)
	}
	if stringCounter != 2 {
		t.Fatalf("expected stringCounter 2, got %d", stringCounter)
	}
}

func TestResetPointerProvider(t *testing.T) {
	val := 42
	scope := New(&val)
	r := scope.Reset()
	if v := r.Get[int](); v != 42 {
		t.Fatalf("expected 42, got %d", v)
	}
}

func TestResetEmptyScope(t *testing.T) {
	r := New().Reset()
	func() {
		defer func() {
			if p := recover(); p == nil {
				t.Fatal("should panic")
			}
		}()
		r.Get[int]()
	}()
}

func TestResetAllTypes(t *testing.T) {
	scope := New(
		func() int { return 42 },
		func() string { return "hello" },
	)
	r := scope.Reset()

	types := make(map[reflect.Type]bool)
	for typ := range r.AllTypes() {
		types[typ] = true
	}
	if !types[reflect.TypeFor[int]()] {
		t.Fatal("int not found in reset scope AllTypes")
	}
	if !types[reflect.TypeFor[string]()] {
		t.Fatal("string not found in reset scope AllTypes")
	}
}

func BenchmarkReset(b *testing.B) {
	scope := New().Fork(assignBenchDefs...)
	for b.Loop() {
		_ = scope.Reset()
	}
}

func BenchmarkResetAccess(b *testing.B) {
	scope := New().Fork(assignBenchDefs...)
	r := scope.Reset()
	var t30 T30
	for b.Loop() {
		r.Assign(&t30)
	}
}
