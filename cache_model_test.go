package dscope

import (
	"math/rand"
	"strconv"
	"testing"
)

func TestBugRegressionScopeCacheModel(t *testing.T) {
	var actualCalls, expectedCalls int
	actual := New(
		func() int {
			actualCalls++
			return actualCalls
		},
		func() string {
			actualCalls++
			return strconv.Itoa(actualCalls)
		},
	)

	var cachedInt, cachedString bool
	var intValue int
	var stringValue string
	getExpected := func(isInt bool) any {
		if isInt {
			if !cachedInt {
				expectedCalls++
				intValue = expectedCalls
				cachedInt = true
			}
			return intValue
		}
		if !cachedString {
			expectedCalls++
			stringValue = strconv.Itoa(expectedCalls)
			cachedString = true
		}
		return stringValue
	}

	rng := rand.New(rand.NewSource(1))
	for step := range 5000 {
		op := rng.Intn(6)
		switch op {
		case 0:
			got := actual.Get[int]()
			want := getExpected(true).(int)
			if got != want || actualCalls != expectedCalls {
				t.Fatalf("step %d: Get[int] = %d, want %d; calls = %d, want %d", step, got, want, actualCalls, expectedCalls)
			}
		case 1:
			got := actual.Get[string]()
			want := getExpected(false).(string)
			if got != want || actualCalls != expectedCalls {
				t.Fatalf("step %d: Get[string] = %q, want %q; calls = %d, want %d", step, got, want, actualCalls, expectedCalls)
			}
		case 2:
			actual = actual.Fork(func() int {
				actualCalls++
				return actualCalls
			})
			cachedInt = false
		case 3:
			actual = actual.Fork(func() string {
				actualCalls++
				return strconv.Itoa(actualCalls)
			})
			cachedString = false
		case 4:
			actual = actual.Reset()
			cachedInt = false
			cachedString = false
		case 5:
			actual = actual.Fork()
		}
		if actualCalls != expectedCalls {
			t.Fatalf("step %d: calls = %d, want %d after op %d", step, actualCalls, expectedCalls, op)
		}
	}
}
