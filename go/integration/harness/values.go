package harness

import (
	"testing"
	"time"
)

// Ptr returns a pointer to a copy of v, to write the expected value of a nullable field.
func Ptr[T any](v T) *T { return &v }

// Deref returns *p and fails the test when p is nil (a null field the test needs).
func Deref[T any](t testing.TB, p *T, what string) T {
	t.Helper()
	if p == nil {
		t.Fatalf("%s is null", what)
	}
	return *p
}

// Find returns the first item of items that match accepts, and fails the test when there is none. Assert on the item
// it returns: a lookup that finds nothing must fail, never pass.
func Find[T any](t testing.TB, items []T, what string, match func(T) bool) T {
	t.Helper()
	for _, item := range items {
		if match(item) {
			return item
		}
	}
	t.Fatalf("%s not found in %d items: %+v", what, len(items), items)
	var none T
	return none
}

// First returns the first item of items and fails the test when there is none.
func First[T any](t testing.TB, items []T, what string) T {
	t.Helper()
	if len(items) == 0 {
		t.Fatalf("%s: the list is empty", what)
	}
	return items[0]
}

// Eventually calls read every 100 ms until it reports ok and returns its value; it fails the test after timeout. Use
// it for what the server writes in the background.
func Eventually[T any](t testing.TB, timeout time.Duration, read func() (T, bool)) T {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if v, ok := read(); ok {
			return v
		}
		if time.Now().After(deadline) {
			t.Fatalf("condition not reached in %s", timeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
