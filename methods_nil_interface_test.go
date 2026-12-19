package dscope

import (
	"errors"
	"testing"
)

type testMethodsNilInterfaceModule interface {
	isDscopeModule()
	Foo() int
}

type testMethodsNilInterfaceOuter struct {
	testMethodsNilInterfaceModule
}

func TestMethodsNilUnexportedAnonymousInterface(t *testing.T) {
	defer func() {
		p := recover()
		if p == nil {
			t.Fatal("should reject a nil unexported anonymous module interface")
		}
		err, ok := p.(error)
		if !ok || !errors.Is(err, ErrBadArgument) {
			t.Fatalf("expected ErrBadArgument, got %T: %v", p, p)
		}
	}()
	Methods(&testMethodsNilInterfaceOuter{})
}
