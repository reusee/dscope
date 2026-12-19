package dscope

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestProviderResetSelfGetDependencyLoop(t *testing.T) {
	type Self int
	var calls atomic.Int64
	scope := New(func(reset Reset) Self {
		if calls.Add(1) > 4 {
			panic("recursive reset did not report a dependency loop")
		}
		return reset().Get[Self]()
	})

	done := make(chan any, 1)
	go func() {
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			_ = scope.Get[Self]()
		}()
		done <- recovered
	}()

	select {
	case recovered := <-done:
		err, ok := recovered.(error)
		if !ok || !errors.Is(err, ErrDependencyLoop) {
			t.Fatalf("self-get through Reset recovered %v, want ErrDependencyLoop", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("self-get through Reset deadlocked")
	}
}
