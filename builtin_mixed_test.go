package dscope

import "testing"

func TestForkBuiltinMixedOutputs(t *testing.T) {
	t.Run("single provider", func(t *testing.T) {
		type X int
		calls := 0
		scope := New(func() (Fork, X) {
			calls++
			return func(defs ...any) Scope { return New() }, X(calls)
		})
		if got := scope.Get[X](); got != 1 {
			t.Fatalf("X = %d, want 1", got)
		}
		if scope.Get[Fork]() == nil {
			t.Fatal("built-in Fork is missing")
		}
		if got := scope.Reset().Get[X](); got != 2 {
			t.Fatalf("X after Reset = %d, want 2", got)
		}
		if calls != 2 {
			t.Fatalf("provider calls = %d, want 2", calls)
		}
	})

	t.Run("two providers", func(t *testing.T) {
		type A int
		type B int
		aCalls, bCalls := 0, 0
		scope := New(
			func() (Fork, A) {
				aCalls++
				return func(defs ...any) Scope { return New() }, A(aCalls)
			},
			func() (Reset, B) {
				bCalls++
				return func() Scope { return New() }, B(bCalls)
			},
		)
		if got := scope.Get[A](); got != 1 {
			t.Fatalf("A = %d, want 1", got)
		}
		if got := scope.Get[B](); got != 1 {
			t.Fatalf("B = %d, want 1", got)
		}
		if aCalls != 1 || bCalls != 1 {
			t.Fatalf("provider calls = (%d, %d), want (1, 1)", aCalls, bCalls)
		}
		if got := scope.Reset().Get[A](); got != 2 {
			t.Fatalf("A after Reset = %d, want 2", got)
		}
		if got := scope.Reset().Get[B](); got != 2 {
			t.Fatalf("B after Reset = %d, want 2", got)
		}
		if aCalls != 2 || bCalls != 2 {
			t.Fatalf("provider calls after resets = (%d, %d), want (2, 2)", aCalls, bCalls)
		}
	})

	t.Run("builtin and real definitions", func(t *testing.T) {
		type X int
		scope := New(func() int { return 1 })
		def0 := func() Fork {
			return func(defs ...any) Scope { return New() }
		}
		def1 := func() X { return 42 }
		for range 2 {
			child := scope.Fork(def0, def1)
			if got := child.Get[X](); got != 42 {
				t.Fatalf("X = %d, want 42", got)
			}
			if got := child.Get[int](); got != 1 {
				t.Fatalf("int = %d, want 1", got)
			}
			if child.Get[Fork]() == nil {
				t.Fatal("built-in Fork is missing")
			}
		}
	})
}
