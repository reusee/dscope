package dscope

import (
	"math/rand"
	"reflect"
	"testing"
)

func TestBugRegressionFlattenModel(t *testing.T) {
	type A int
	type B int
	type C int
	type D int
	type E string
	type F bool

	scope := New(
		func() A { return 1 },
		func() B { return 10 },
		func(a A) C { return C(int(a) + 100) },
		func(b B) D { return D(int(b) + 1000) },
		func(a A, b B) (E, F) {
			return E(string(rune('a' + int(a) + int(b)))), F(int(a)+int(b) == 11)
		},
	)
	types := []reflect.Type{
		reflect.TypeFor[A](),
		reflect.TypeFor[B](),
		reflect.TypeFor[C](),
		reflect.TypeFor[D](),
		reflect.TypeFor[E](),
		reflect.TypeFor[F](),
	}
	rng := rand.New(rand.NewSource(7))
	for step := range 300 {
		switch rng.Intn(7) {
		case 0:
			value := A(rng.Intn(5) + 1)
			scope = scope.Fork(func() A { return value })
		case 1:
			value := B(rng.Intn(5) + 1)
			scope = scope.Fork(func() B { return value })
		case 2:
			value := A(rng.Intn(5) + 1)
			other := B(rng.Intn(5) + 1)
			scope = scope.Fork(func() (A, B) { return value, other })
		case 3:
			scope = scope.Fork(func() string { return "x" })
		case 4:
			scope = scope.Reset()
		case 5:
			scope = Scope{values: scope.values.flatten(), signature: scope.signature}
		case 6:
			value := E("override")
			scope = scope.Fork(func() E { return value })
		}
		flat := Scope{values: scope.values.flatten(), signature: scope.signature}
		for _, typ := range types {
			got := scope.GetType(typ).Interface()
			want := flat.GetType(typ).Interface()
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("step %d type %v: scope = %#v, flat = %#v", step, typ, got, want)
			}
		}
	}
}
