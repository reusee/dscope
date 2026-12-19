package dscope

import (
	"errors"
	"testing"
	"time"
)

func TestProviderSelfGetDependencyLoop(t *testing.T) {
	type Self int
	var scope Scope
	scope = New(func() Self {
		return scope.Get[Self]()
	})

	done := make(chan any, 1)
	go func() {
		var recovered any
		func() {
			defer func() {
				recovered = recover()
			}()
			_ = scope.Get[Self]()
		}()
		done <- recovered
	}()

	select {
	case recovered := <-done:
		err, ok := recovered.(error)
		if !ok || !errors.Is(err, ErrDependencyLoop) {
			t.Fatalf("self-get recovered %v, want ErrDependencyLoop", recovered)
		}
	case <-time.After(time.Second):
		t.Fatal("self-get deadlocked")
	}
}
