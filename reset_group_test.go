package dscope

import "testing"

func TestResetGroupMultiOutputSharedAcrossFlattening(t *testing.T) {
	type A int
	type B int
	type E int
	type F int
	calls := 0
	child := New(
		func() A { return 1 },
		func() B { return 10 },
		func(a A, b B) (E, F) {
			calls++
			base := int(a)*1000 + int(b)*100
			return E(base + calls), F(base + calls*10)
		},
	).Fork(func() A { return 2 }).Fork(func() B { return 3 })
	flat1 := Scope{values: child.values.flattenMerged(), signature: child.signature}
	flat2 := Scope{values: child.values.flattenMerged(), signature: child.signature}
	gotE1 := flat1.Get[E]()
	gotF1 := flat1.Get[F]()
	gotE2 := flat2.Get[E]()
	gotF2 := flat2.Get[F]()
	gotEC := child.Get[E]()
	gotFC := child.Get[F]()
	if calls != 1 {
		t.Fatalf("provider calls = %d, want 1", calls)
	}
	if gotE1 != 2301 || gotF1 != 2310 {
		t.Fatalf("flat values = (%d, %d), want (2301, 2310)", gotE1, gotF1)
	}
	if gotE1 != gotE2 || gotE1 != gotEC || gotF1 != gotF2 || gotF1 != gotFC {
		t.Fatalf("values differ: flat1=(%d,%d) flat2=(%d,%d) child=(%d,%d)",
			gotE1, gotF1, gotE2, gotF2, gotEC, gotFC)
	}
}

func TestResetGroupResetInvalidatesSharedValue(t *testing.T) {
	type A int
	type B int
	type E int
	calls := 0
	child := New(
		func() A { return 1 },
		func() B { return 10 },
		func(a A, b B) E {
			calls++
			return E(int(a)*1000 + int(b)*100 + calls)
		},
	).Fork(func() A { return 2 }).Fork(func() B { return 3 })
	flat := Scope{values: child.values.flattenMerged(), signature: child.signature}
	if got := flat.Get[E](); got != 2301 {
		t.Fatalf("flat E = %d, want 2301", got)
	}
	reset := flat.Reset()
	if got := reset.Get[E](); got != 2302 {
		t.Fatalf("reset E = %d, want 2302", got)
	}
	if got := child.Get[E](); got != 2301 {
		t.Fatalf("child E after reset = %d, want cached 2301", got)
	}
	if got := flat.Get[E](); got != 2301 {
		t.Fatalf("flat E after reset = %d, want cached 2301", got)
	}
	if calls != 2 {
		t.Fatalf("provider calls = %d, want 2", calls)
	}
}

func TestWithResetChainGroupsPendingSuffix(t *testing.T) {
	original := &_Initializer{Def: func() int { return 1 }}
	first := &_ResetState{}
	second := &_ResetState{}
	third := &_ResetState{}
	firstFresh := original.reset()
	first.resetCache().Store(original, &_initPair{key: original, fresh: firstFresh})

	got := withResetChain(original, []*_ResetState{first, second, third})
	if len(got.resetChain) != 1 || got.resetChain[0].group == nil {
		t.Fatalf("reset chain = %v, want one composite group", got.resetChain)
	}
	group := got.resetChain[0].group
	if len(group) != 2 || group[0] != second || group[1] != third {
		t.Fatalf("pending group = %v, want [second third]", group)
	}
	resolved := got.resolved()
	secondPair, ok := second.resetCache().Load(firstFresh)
	if !ok {
		t.Fatal("second reset state was dropped")
	}
	secondFresh := secondPair.(*_initPair).fresh
	if secondFresh == firstFresh {
		t.Fatal("second reset state did not create a fresh initializer")
	}
	thirdPair, ok := third.resetCache().Load(secondFresh)
	if !ok {
		t.Fatal("third reset state was not applied after second")
	}
	thirdFresh := thirdPair.(*_initPair).fresh
	if thirdFresh == secondFresh {
		t.Fatal("third reset state did not create a fresh initializer")
	}
	if resolved != thirdFresh {
		t.Fatalf("resolved initializer does not match final fresh initializer")
	}
}
