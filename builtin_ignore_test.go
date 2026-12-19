package dscope

import "testing"

func TestForkBuiltinDefinitionAddsNoLayer(t *testing.T) {
	tests := []struct {
		name string
		def  any
	}{
		{"Fork", func() Fork { return func(defs ...any) Scope { return New() } }},
		{"InjectStruct", func() InjectStruct { return func(any) {} }},
		{"Reset", func() Reset { return func() Scope { return New() } }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			type A int
			type B int
			calls := 0
			scope := New(
				func() A { return 1 },
				func(f Fork) B {
					calls++
					_ = f
					return B(calls)
				},
			)
			if got := scope.Get[B](); got != 1 {
				t.Fatalf("base B = %d, want 1", got)
			}
			child := scope.Fork(test.def)
			if got := child.Get[B](); got != 1 {
				t.Fatalf("child B = %d, want cached 1 (calls=%d)", got, calls)
			}
			if calls != 1 {
				t.Fatalf("provider calls = %d, want 1", calls)
			}
			if child.values != scope.values || child.signature != scope.signature {
				t.Fatal("builtin-only fork changed the scope")
			}
		})
	}

	t.Run("mixed outputs", func(t *testing.T) {
		type X int
		scope := New(func() (Fork, X) {
			return func(defs ...any) Scope { return New() }, X(42)
		})
		if got := scope.Get[X](); got != 42 {
			t.Fatalf("X = %d, want 42", got)
		}
		if got := scope.Get[Fork](); got == nil {
			t.Fatal("built-in Fork is missing")
		}
	})
}
