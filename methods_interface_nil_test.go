package dscope

import (
	"errors"
	"testing"
)

type TestNilInterfaceProbe interface {
	isDscopeModule()
	Foo() int
}

type testNilInterfaceProbeImpl struct {
	Module
}

func (testNilInterfaceProbeImpl) Foo() int { return 42 }

type testNilInterfaceProbeOuter struct {
	TestNilInterfaceProbe
}

func TestMethodsNilInterfaceHoldingNilPointerRepro(t *testing.T) {
	var impl *testNilInterfaceProbeImpl
	outer := &testNilInterfaceProbeOuter{TestNilInterfaceProbe: impl}
	defs := Methods(outer)
	if len(defs) != 1 {
		t.Fatalf("got %d definitions, want 1", len(defs))
	}
	fn, ok := defs[0].(func() int)
	if !ok {
		t.Fatalf("definition has type %T, want func() int", defs[0])
	}
	if got := fn(); got != 42 {
		t.Fatalf("got %d, want 42", got)
	}
}

func TestMethodsNilUnexportedInterfaceHoldingNilPointerRepro(t *testing.T) {
	var impl *testNilInterfaceProbeImpl
	outer := &testMethodsNilInterfaceOuter{testMethodsNilInterfaceModule: impl}
	defer func() {
		p := recover()
		if p == nil {
			t.Fatal("should reject a nil dynamic pointer in an unexported anonymous interface")
		}
		err, ok := p.(error)
		if !ok || !errors.Is(err, ErrBadArgument) {
			t.Fatalf("expected ErrBadArgument, got %T: %v", p, p)
		}
	}()
	Methods(outer)
}
