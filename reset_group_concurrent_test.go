package dscope

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestResetGroupConcurrentSharedEvaluation(t *testing.T) {
	type A int
	type B int
	type E int
	var calls atomic.Int64
	child := New(
		func() A { return 1 },
		func() B { return 10 },
		func(a A, b B) E {
			calls.Add(1)
			return E(int(a)*1000 + int(b)*100 + int(calls.Load()))
		},
	).Fork(func() A { return 2 }).Fork(func() B { return 3 })
	flat := Scope{values: child.values.flattenMerged(), signature: child.signature}
	const workers = 32
	var wg sync.WaitGroup
	values := make(chan E, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			values <- flat.Get[E]()
		}()
	}
	wg.Wait()
	close(values)
	for got := range values {
		if got != 2301 {
			t.Fatalf("E = %d, want 2301", got)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("provider calls = %d, want 1", got)
	}
	if got := child.Get[E](); got != 2301 {
		t.Fatalf("child E = %d, want shared value 2301", got)
	}
}
