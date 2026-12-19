package dscope

import "testing"

type TestShadowChainResult int

type TestShadowChainMiddleResult string

type TestShadowChainInner struct {
	Module
}

func (TestShadowChainInner) Provider() TestShadowChainResult { return 1 }

type TestShadowChainMiddle struct {
	Module
	TestShadowChainInner
}

func (TestShadowChainMiddle) Provider() TestShadowChainMiddleResult { return "middle" }

type TestShadowChainOuter struct {
	Module
	TestShadowChainMiddle
}

func (TestShadowChainOuter) Provider() TestShadowChainResult { return 2 }

func TestMethodsShadowChainSignatures(t *testing.T) {
	scope := New(Methods(new(TestShadowChainOuter))...)
	if got := scope.Get[TestShadowChainResult](); got != 2 {
		t.Fatalf("outer provider = %d, want 2", got)
	}
	if got := scope.Get[TestShadowChainMiddleResult](); got != "middle" {
		t.Fatalf("middle provider = %q, want middle", got)
	}
}
