package dscope

import (
	"reflect"
	"testing"
)

func TestBugRegressionForkAboveLazyResetOverPartialReset(t *testing.T) {
	type Config int
	type Service int
	base := New(
		func() Config { return 1 },
		func(c Config) Service { return Service(c) },
	)
	child := base.Fork(func() Config { return 2 })
	reset := child.Reset()
	forked := reset.Fork(func() string { return "x" })
	if got := forked.Get[Service](); got != 2 {
		t.Fatalf("Service = %d, want 2", got)
	}
	if got := forked.Get[Config](); got != 2 {
		t.Fatalf("Config = %d, want 2", got)
	}
	if got := forked.Get[string](); got != "x" {
		t.Fatalf("string = %q, want x", got)
	}
}

func TestBugRegressionFlattenPartialResetAboveLazyReset(t *testing.T) {
	type Config int
	type Service int
	type Extra int
	base := New(
		func() Config { return 1 },
		func(c Config) Service { return Service(c) },
	)
	child := base.Fork(func() Config { return 2 })
	reset := child.Reset()
	forked := reset.Fork(func() (Config, Extra) { return 3, 4 })
	flat := Scope{values: forked.values.flatten(), signature: forked.signature}
	if got := flat.Get[Service](); got != 3 {
		t.Fatalf("Service = %d, want 3", got)
	}
	if got := flat.Get[Extra](); got != 4 {
		t.Fatalf("Extra = %d, want 4", got)
	}
}

func TestBugRegressionFlattenSharesColdPartialResetChain(t *testing.T) {
	type A int
	type B int
	type E int
	calls := 0
	defs := []any{
		func() A { return 1 },
		func() B { return 10 },
		func(a A, b B) E {
			calls++
			return E(int(a)*1000 + int(b)*100 + calls)
		},
	}
	for i := range 61 {
		typ := reflect.StructOf([]reflect.StructField{{
			Name: "F" + string(rune(0x410+i)),
			Type: reflect.TypeFor[int](),
		}})
		defs = append(defs, reflect.MakeFunc(
			reflect.FuncOf(nil, []reflect.Type{typ}, false),
			func([]reflect.Value) []reflect.Value {
				return []reflect.Value{reflect.Zero(typ)}
			},
		).Interface())
	}
	child := New(defs...).Fork(func() A { return 2 }).Fork(func() B { return 3 })
	flat := Scope{values: child.values.flatten(), signature: child.signature}
	want := child.Get[E]()
	if want != 2301 {
		t.Fatalf("child E = %d, want 2301", want)
	}
	if got := flat.Get[E](); got != want {
		t.Fatalf("flat E = %d, want shared value %d", got, want)
	}
	if calls != 1 {
		t.Fatalf("provider calls = %d, want 1", calls)
	}
}
