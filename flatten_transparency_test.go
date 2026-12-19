package dscope

import (
	"sync/atomic"
	"testing"
)

func TestBugRegressionFlattenPreservesWarmCaches(t *testing.T) {
	type A int
	type B int
	type C int
	var calls atomic.Int64
	scope := New(
		func() A {
			calls.Add(1)
			return 1
		},
		func() B {
			calls.Add(1)
			return 2
		},
		func(a A) C {
			calls.Add(1)
			return C(a)
		},
	)
	next := A(10)
	for step := range 80 {
		a := scope.Get[A]()
		b := scope.Get[B]()
		c := scope.Get[C]()
		before := calls.Load()
		flat := Scope{values: scope.values.flatten(), signature: scope.signature}
		if got := flat.Get[A](); got != a {
			t.Fatalf("step %d: flattened A = %d, want %d", step, got, a)
		}
		if got := flat.Get[B](); got != b {
			t.Fatalf("step %d: flattened B = %d, want %d", step, got, b)
		}
		if got := flat.Get[C](); got != c {
			t.Fatalf("step %d: flattened C = %d, want %d", step, got, c)
		}
		if got := calls.Load(); got != before {
			t.Fatalf("step %d: flatten triggered %d provider calls", step, got-before)
		}
		if got := scope.Get[C](); got != c {
			t.Fatalf("step %d: original C changed from %d to %d", step, c, got)
		}
		switch step % 4 {
		case 0:
			value := next
			next++
			scope = scope.Fork(func() A {
				calls.Add(1)
				return value
			})
		case 1:
			scope = scope.Fork(func() string { return "x" })
		case 2:
			scope = scope.Reset()
		case 3:
			scope = flat
		}
	}
}
