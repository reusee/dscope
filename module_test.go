package dscope

import (
	"errors"
	"testing"
)

type mod1 struct {
	Module
	Mod2 mod2
	Mod3 mod3
}

type mod2 struct {
	Module
}

func (mod2) Int() int {
	return 42
}

func (mod2) Int8() int8 {
	return 42
}

type mod3 struct {
	Module
}

func (mod3) Int16() int16 {
	return 42
}

type noProviderModule struct {
	Module
}

func TestModule(t *testing.T) {
	scope := New(
		Provide(float32(42)),
		new(mod1),
		Provide(float64(42)),
	)
	scope.Get[float32]()
	scope.Get[int]()
	scope.Get[int8]()
	scope.Get[float64]()
	scope.Get[int16]()
}

func TestForkNoProviderModuleAddsNoLayer(t *testing.T) {
	scopes := map[string]Scope{
		"value":   New(noProviderModule{}),
		"pointer": New(new(noProviderModule)),
	}
	for name, scope := range scopes {
		if scope.values != Universe.values {
			t.Fatalf("%s: values changed", name)
		}
		if scope.signature != Universe.signature {
			t.Fatalf("%s: signature changed", name)
		}
	}

	base := New(func() int { return 42 })
	forked := base.Fork(noProviderModule{})
	if forked.values != base.values {
		t.Fatal("fork values changed")
	}
	if forked.signature != base.signature {
		t.Fatal("fork signature changed")
	}
}

func TestNilModuleDefinition(t *testing.T) {
	var module *mod1
	defer func() {
		p := recover()
		if p == nil {
			t.Fatal("nil module definition should panic")
		}
		err, ok := p.(error)
		if !ok {
			t.Fatalf("panic value not an error: %v", p)
		}
		if !errors.Is(err, ErrBadArgument) {
			t.Fatalf("expected ErrBadArgument, got %T: %v", p, p)
		}
	}()
	New(module)
}
