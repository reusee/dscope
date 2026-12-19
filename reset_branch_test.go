package dscope

import (
	"sync/atomic"
	"testing"
)

func TestBugRegressionResetBranchFlattenDoesNotChangeSiblingCache(t *testing.T) {
	var calls atomic.Int64
	base := New(func() int {
		return int(calls.Add(1))
	})
	if got := base.Get[int](); got != 1 {
		t.Fatalf("base = %d, want 1", got)
	}
	r1 := base.Reset()
	if got := r1.Get[int](); got != 2 {
		t.Fatalf("r1 = %d, want 2", got)
	}
	r2 := r1.Reset()
	child := r2.Fork(func() string { return "x" })
	flat := Scope{values: child.values.flatten(), signature: child.signature}
	if got := flat.Get[int](); got != 3 {
		t.Fatalf("flat = %d, want 3", got)
	}
	if got := r1.Get[int](); got != 2 {
		t.Fatalf("r1 after flat = %d, want cached 2", got)
	}
	if got := r2.Get[int](); got != 3 {
		t.Fatalf("r2 after flat = %d, want cached 3", got)
	}
	if got := base.Get[int](); got != 1 {
		t.Fatalf("base after flat = %d, want cached 1", got)
	}
}
