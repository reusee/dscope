package dscope

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

type testMethodsDefinedPointer *TestMethodsFoo

type testMethodsDefinedRecursivePointer *testMethodsRecursivePointerModule

type testMethodsRecursiveNonModulePointer *testMethodsRecursiveNonModulePointer

type testMethodsRecursiveNonModuleOuter struct {
	Module
	Next testMethodsRecursiveNonModulePointer
}

func (testMethodsRecursiveNonModuleOuter) Value() int { return 42 }

type testMethodsRecursivePointerA *testMethodsRecursivePointerB

type testMethodsRecursivePointerB *testMethodsRecursivePointerA

type testMethodsStateOuter struct {
	*TestMethodsFoo
	N int
}

func (o *testMethodsStateOuter) Own() int64 {
	o.N++
	return int64(o.N)
}

type testMethodsShadowOuter struct {
	*TestMethodsFoo
}

type testMethodsUnexportedEmbeddedOuter struct {
	*testMethodsValueMod
}

type testMethodsNoProviderInner struct {
	Module
}

type testMethodsNoProviderOuter struct {
	*testMethodsNoProviderInner
}

func TestMethodsNilEmbeddedPromotion(t *testing.T) {
	outer := &testMethodsNilPromotedOuter{}
	defs := Methods(outer)
	scope := New(defs...)
	if got := scope.Get[int](); got != 42 {
		t.Fatalf("got %d, want 42", got)
	}
}

func TestMethodsNilEmbeddedPromotionKeepsOuterReceiver(t *testing.T) {
	outer := &testMethodsStateOuter{}
	defs := Methods(outer)
	var own func() int64
	for _, def := range defs {
		if fn, ok := def.(func() int64); ok {
			own = fn
		}
	}
	if own == nil {
		t.Fatal("outer method not discovered")
	}
	if got := own(); got != 1 {
		t.Fatalf("got %d, want 1", got)
	}
	if got := own(); got != 2 {
		t.Fatalf("got %d, want 2", got)
	}
	if outer.N != 2 {
		t.Fatalf("outer receiver was copied: N = %d, want 2", outer.N)
	}
}

func TestMethodsShadowedEmbeddedMethod(t *testing.T) {
	outer := &testMethodsShadowOuter{}
	defs := Methods(outer)
	if len(defs) != 1 {
		t.Fatalf("got %d definitions, want 1", len(defs))
	}
	fn, ok := defs[0].(func() int)
	if !ok {
		t.Fatalf("definition has type %T, want func() int", defs[0])
	}
	if got := fn(); got != 7 {
		t.Fatalf("got %d, want 7", got)
	}
}

func (*testMethodsShadowOuter) Foo() int { return 7 }

func TestMethods(t *testing.T) {
	s := New(Methods(new(TestMethodsFoo))...)
	if s.Get[int]() != 42 {
		t.Fatal()
	}
}

func TestMethodsNilUnexportedNoProviderModule(t *testing.T) {
	defs := Methods(&testMethodsNoProviderOuter{})
	if len(defs) != 0 {
		t.Fatalf("got %d definitions, want 0", len(defs))
	}
}

func TestMethodsNilUnexportedEmbeddedModule(t *testing.T) {
	defer func() {
		p := recover()
		if p == nil {
			t.Fatal("should reject a nil unexported anonymous module pointer")
		}
		err, ok := p.(error)
		if !ok || !errors.Is(err, ErrBadArgument) {
			t.Fatalf("expected ErrBadArgument, got %T: %v", p, p)
		}
	}()
	Methods(&testMethodsUnexportedEmbeddedOuter{})
}

func TestMethodsRejectsMutuallyRecursivePointerChain(t *testing.T) {
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		var object testMethodsRecursivePointerA
		Methods(object)
	}()
	select {
	case p := <-done:
		if p == nil {
			t.Fatal("should panic")
		}
		err, ok := p.(error)
		if !ok || !errors.Is(err, ErrBadArgument) {
			t.Fatalf("expected ErrBadArgument, got %T: %v", p, p)
		}
	case <-time.After(time.Second):
		t.Fatal("Methods did not reject mutually recursive pointer types")
	}
}

func TestMethodsDefinedPointerChain(t *testing.T) {
	m := &TestMethodsFoo{}
	p := testMethodsDefinedPointer(m)
	defs := Methods(p)
	if len(defs) != 1 {
		t.Fatalf("got %d definitions, want 1", len(defs))
	}
	scope := New(defs...)
	if got := scope.Get[int](); got != 42 {
		t.Fatalf("got %d, want 42", got)
	}
}

func TestMethodsDefinedPointerRecursiveFieldVisitedOnce(t *testing.T) {
	m := &testMethodsRecursivePointerModule{}
	m.Next = m
	defs := Methods(testMethodsDefinedRecursivePointer(m))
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

func TestMethodsPointerChainModuleField(t *testing.T) {
	outer := &struct {
		Module
		Inner **TestMethodsFoo
	}{Inner: new(*TestMethodsFoo)}
	defs := Methods(outer)
	if len(defs) != 1 {
		t.Fatalf("got %d definitions, want 1", len(defs))
	}
	scope := New(defs...)
	if got := scope.Get[int](); got != 42 {
		t.Fatalf("got %d, want 42", got)
	}
}

func TestMethodsIgnoresRecursiveNonModuleField(t *testing.T) {
	defs := Methods(testMethodsRecursiveNonModuleOuter{})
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

type TestMethodsFoo struct {
	Module
}

type testMethodsNilPromotedOuter struct {
	*TestMethodsFoo
}

func (TestMethodsFoo) Foo() int {
	return 42
}

type testMethodsRecursivePointerModule struct {
	Module
	Next *testMethodsRecursivePointerModule
}

func (*testMethodsRecursivePointerModule) Value() int { return 42 }

func TestMethodFromFields(t *testing.T) {
	type Foo struct {
		Foo TestMethodsFoo
	}
	defs := Methods(new(Foo))
	if len(defs) == 0 {
		t.Fatal()
	}
}

func TestMethodsNil(t *testing.T) {

	t.Run("nil typed", func(t *testing.T) {
		type M struct {
			Module
		}
		Methods((*M)(nil))
	})

	t.Run("nil pointer to interface", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			object any
			typ    string
		}{
			{"single", (*io.Reader)(nil), "*io.Reader"},
			{"double", (**io.Reader)(nil), "**io.Reader"},
			{"triple", (***io.Reader)(nil), "***io.Reader"},
		} {
			func() {
				defer func() {
					p := recover()
					if p == nil {
						t.Fatalf("%s: should panic", tc.name)
					}
					msg := fmt.Sprintf("%v", p)
					if !strings.Contains(msg, "nil pointer to interface "+tc.typ) {
						t.Fatalf("%s: got %s", tc.name, msg)
					}
				}()
				Methods(tc.object)
			}()
		}
	})

	t.Run("nil interface", func(t *testing.T) {
		func() {
			defer func() {
				p := recover()
				if p == nil {
					t.Fatal("should panic")
				}
				msg := fmt.Sprintf("%v", p)
				if !strings.Contains(msg, "invalid value") {
					t.Fatalf("got %s", msg)
				}
			}()
			Methods((io.Reader)(nil))
		}()
	})
}

type testMethodsValueMod struct {
	Module
}

func (testMethodsValueMod) Value() int64    { return 1 }
func (*testMethodsValueMod) Pointer() int32 { return 2 }

type testMethodsContainer struct {
	Module
	V testMethodsValueMod
}

func TestMethodsNilChainProviderCallable(t *testing.T) {
	// A typed nil pointer anywhere on the chain must be materialised, so a
	// provider collected from a mid-chain pointer binds to a non-nil receiver
	// instead of panicking when invoked.
	t.Run("nil double pointer", func(t *testing.T) {
		scope := New(Methods((**TestMethodsFoo)(nil))...)
		if v := scope.Get[int](); v != 42 {
			t.Fatalf("expected 42, got %d", v)
		}
	})
	t.Run("nil triple pointer", func(t *testing.T) {
		scope := New(Methods((***TestMethodsFoo)(nil))...)
		if v := scope.Get[int](); v != 42 {
			t.Fatalf("expected 42, got %d", v)
		}
	})
	t.Run("non-nil outer nil inner", func(t *testing.T) {
		scope := New(Methods(new(*TestMethodsFoo))...)
		if v := scope.Get[int](); v != 42 {
			t.Fatalf("expected 42, got %d", v)
		}
	})
	t.Run("value and pointer receivers", func(t *testing.T) {
		scope := New(Methods((**testMethodsValueMod)(nil))...)
		if v := scope.Get[int64](); v != 1 {
			t.Fatalf("expected 1, got %d", v)
		}
		if v := scope.Get[int32](); v != 2 {
			t.Fatalf("expected 2, got %d", v)
		}
	})
}

type testMethodsRootValue struct {
	Module
}

func (testMethodsRootValue) Value() int64    { return 1 }
func (*testMethodsRootValue) Pointer() int32 { return 2 }

func TestMethodsRecursivePointer(t *testing.T) {
	type RecursivePointer *RecursivePointer
	var pointer RecursivePointer

	defer func() {
		panicValue := recover()
		if panicValue == nil {
			t.Fatal("should panic")
		}
		err, ok := panicValue.(error)
		if !ok {
			t.Fatalf("panic value not an error: %v", panicValue)
		}
		if !strings.Contains(err.Error(), "recursive pointer type") {
			t.Fatalf("unexpected error message: %v", err)
		}
	}()

	Methods(pointer)
}

type testMethodsPromotedLeaf struct {
	Module
}

func (testMethodsPromotedLeaf) LeafValue() int32 { return 2 }

// TestMethodsPromotedInner defines a method of its own and carries a named
// module field, so it exercises both promotion and descent. The type name is
// exported because an embedded field whose type name is unexported is itself
// an unexported field, which method discovery skips.
type TestMethodsPromotedInner struct {
	Module
	Leaf testMethodsPromotedLeaf
}

func (TestMethodsPromotedInner) InnerValue() int64 { return 1 }

// testMethodsPromotedOuter embeds an exported module by value, so InnerValue is
// promoted into its method set.
type testMethodsPromotedOuter struct {
	TestMethodsPromotedInner
}

func (testMethodsPromotedOuter) OuterValue() string { return "outer" }

func TestMethodsEmbeddedModulePromotion(t *testing.T) {
	// InnerValue is promoted into Outer, so discovery must collect it once:
	// before the fix this returned four definitions and New panicked with
	// "int64 has multiple definitions in the same Fork call".
	defs := Methods(new(testMethodsPromotedOuter))
	if n := len(defs); n != 3 {
		t.Fatalf("expected 3 definitions, got %d", n)
	}

	scope := New(defs...)
	if v := scope.Get[int64](); v != 1 {
		t.Fatalf("promoted module method not provided: got %d", v)
	}
	if v := scope.Get[string](); v != "outer" {
		t.Fatalf("module's own method not provided: got %s", v)
	}
	if v := scope.Get[int32](); v != 2 {
		t.Fatalf("method of a named module field inside an embedded module not provided: got %d", v)
	}
}

// TestMethodsAddressability verifies that method discovery finds the methods of
// pointer receivers on values that are not addressable: a module held in a
// field, a module passed by value, and a root struct passed by value.
func TestMethodsAddressability(t *testing.T) {
	for _, tc := range []struct {
		name   string
		object any
	}{
		{"container pointer", &testMethodsContainer{}},
		{"container value", testMethodsContainer{}},
		{"root value", testMethodsRootValue{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope := New(Methods(tc.object)...)
			if v := scope.Get[int64](); v != 1 {
				t.Fatalf("expected 1, got %d", v)
			}
			if v := scope.Get[int32](); v != 2 {
				t.Fatalf("expected 2, got %d", v)
			}
		})
	}
}

func TestMethodsPointerToNilInterface(t *testing.T) {
	for _, tc := range []struct {
		name   string
		object any
		typ    string
	}{
		{"single pointer", new(io.Reader), "*io.Reader"},
		{"double pointer", new(*io.Reader), "**io.Reader"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				p := recover()
				if p == nil {
					t.Fatal("should panic")
				}
				err, ok := p.(error)
				if !ok {
					t.Fatalf("panic value not an error: %v", p)
				}
				msg := err.Error()
				if !strings.Contains(msg, "bad argument") {
					t.Fatalf("unexpected error: %s", msg)
				}
				if !strings.Contains(msg, "nil pointer to interface "+tc.typ) {
					t.Fatalf("unexpected error: %s", msg)
				}
			}()
			Methods(tc.object)
		})
	}
}

func TestMethodsDuplicateNilPointerToInterfaceRejected(t *testing.T) {
	type moduleInterface interface {
		isDscopeModule()
		Foo() int
	}
	type outer struct {
		Module
		A *moduleInterface
		B *moduleInterface
	}
	var impl moduleInterface = TestMethodsFoo{}
	object := &outer{A: &impl}
	defer func() {
		p := recover()
		if p == nil {
			t.Fatal("should reject a nil pointer to interface after the same type was visited")
		}
		err, ok := p.(error)
		if !ok || !errors.Is(err, ErrBadArgument) {
			t.Fatalf("expected ErrBadArgument, got %T: %v", p, p)
		}
	}()
	Methods(object)
}

func TestMethodsPointerToInterfaceModule(t *testing.T) {
	var holder any = new(TestMethodsFoo)
	defs := Methods(&holder)
	if len(defs) != 1 {
		t.Fatalf("got %d definitions, want 1", len(defs))
	}
	scope := New(defs...)
	if got := scope.Get[int](); got != 42 {
		t.Fatalf("got %d, want 42", got)
	}
}

func TestMethodsInterfaceHoldingNilPointer(t *testing.T) {
	var holder any = (*TestMethodsFoo)(nil)
	scope := New(Methods(&holder)...)
	if got := scope.Get[int](); got != 42 {
		t.Fatalf("got %d, want 42", got)
	}
}

func TestMethodsPointerChainVisitsIntermediateTypeOnce(t *testing.T) {
	m := &testMethodsRecursivePointerModule{}
	m.Next = m
	defs := Methods(&m)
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

func TestMethodsDistinctInstancesOfSameType(t *testing.T) {
	defs := Methods(TestMethodsFoo{}, TestMethodsFoo{})
	if len(defs) != 2 {
		t.Fatalf("got %d definitions, want 2", len(defs))
	}
	for i, def := range defs {
		fn, ok := def.(func() int)
		if !ok {
			t.Fatalf("definition %d has type %T, want func() int", i, def)
		}
		if got := fn(); got != 42 {
			t.Fatalf("definition %d returned %d, want 42", i, got)
		}
	}
}

func TestMethodsDoesNotMutateCallerPointers(t *testing.T) {
	t.Run("nil inner module pointer", func(t *testing.T) {
		var inner *TestMethodsFoo
		defs := Methods(&inner)
		if inner != nil {
			t.Fatal("Methods mutated caller's nil *TestMethodsFoo pointer")
		}
		scope := New(defs...)
		if got := scope.Get[int](); got != 42 {
			t.Fatalf("got %d, want 42", got)
		}
	})

	t.Run("nil inner pointer to interface", func(t *testing.T) {
		var inner *io.Reader
		func() {
			defer func() {
				p := recover()
				if p == nil {
					t.Fatal("should panic")
				}
				err, ok := p.(error)
				if !ok || !errors.Is(err, ErrBadArgument) {
					t.Fatalf("expected ErrBadArgument, got %T: %v", p, p)
				}
			}()
			Methods(&inner)
		}()
		if inner != nil {
			t.Fatal("Methods materialised and mutated caller's nil *io.Reader pointer on interface chain")
		}
	})
}

func TestMethodsSiblingEmbeddedModulesDoNotDuplicateProviders(t *testing.T) {
	defs := Methods(new(TestMethodsSiblingOuter))
	if len(defs) != 1 {
		t.Fatalf("got %d definitions, want 1", len(defs))
	}
	if got := New(defs...).Get[int](); got != 42 {
		t.Fatalf("got %d, want 42", got)
	}
}

type TestMethodsSiblingLeft struct {
	TestMethodsFoo
}

type TestMethodsSiblingOuter struct {
	TestMethodsSiblingLeft
	TestMethodsSiblingRight
}

type TestMethodsSiblingRight struct {
	TestMethodsFoo
}
