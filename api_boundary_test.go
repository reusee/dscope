package dscope

import (
	"errors"
	"testing"
)

func TestEmptyScopeAllTypes(t *testing.T) {
	for _, scope := range []Scope{Universe, New()} {
		count := 0
		for typ := range scope.AllTypes() {
			if typ == nil {
				t.Fatal("AllTypes returned a nil type")
			}
			count++
		}
		if count != 3 {
			t.Fatalf("AllTypes returned %d types, want 3 built-ins", count)
		}
	}
}

func TestNilReflectType(t *testing.T) {
	tests := []struct {
		name string
		fn   func()
	}{
		{"GetType", func() { Universe.GetType(nil) }},
		{"TryGetType", func() { _, _ = Universe.TryGetType(nil) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			defer func() {
				got := recover()
				if got == nil {
					t.Fatal("expected a panic")
				}
				err, ok := got.(error)
				if !ok || !errors.Is(err, ErrBadArgument) {
					t.Fatalf("panic = %v, want ErrBadArgument", got)
				}
			}()
			test.fn()
		})
	}
}
