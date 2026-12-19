package harness

import (
	"slices"
	"strings"
	"testing"
	"time"
)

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
	i := slices.IndexFunc(items, match)
	if i < 0 {
		t.Fatalf("%s not found in %d items: %+v", what, len(items), items)
	}
	return items[i]
}

// First returns the first item of items and fails the test when there is none.
func First[T any](t testing.TB, items []T, what string) T {
	t.Helper()
	if len(items) == 0 {
		t.Fatalf("%s: the list is empty", what)
	}
	return items[0]
}

// Only returns the one item of items and fails the test when there are none or more than one.
func Only[T any](t testing.TB, items []T, what string) T {
	t.Helper()
	if len(items) != 1 {
		t.Fatalf("%s: %d items, want 1", what, len(items))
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

// Pluck lists what pick returns for each item, in order.
func Pluck[T, R any](items []T, pick func(T) R) []R {
	out := make([]R, len(items))
	for i, item := range items {
		out[i] = pick(item)
	}
	return out
}

// Only returns the one item of items and fails the test when there are none or more than one.
func Only[T any](t testing.TB, items []T, what string) T {
	t.Helper()
	if len(items) != 1 {
		t.Fatalf("%s: %d items, want 1", what, len(items))
	}
	return items[0]
}

// HashText is a text that looks like a sha256 in hex: 64 times the text c.
func HashText(c string) string { return strings.Repeat(c, 64) }
