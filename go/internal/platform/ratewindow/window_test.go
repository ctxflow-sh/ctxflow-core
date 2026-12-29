package ratewindow_test

import (
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ratewindow"
)

const (
	length = time.Minute
	// capacity is more than the keys any case uses.
	capacity = 100
)

// clock is the time a window reads; it starts on a boundary of the window, counted from the epoch.
type clock struct{ t time.Time }

func newClock() *clock                   { return &clock{t: time.Unix(0, 0).Add(1000 * length)} }
func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

// allowed calls Allow n times and counts the calls it lets through.
func allowed(w *ratewindow.Window[string], key string, n int) int {
	count := 0
	for range n {
		if w.Allow(key) {
			count++
		}
	}
	return count
}

func newWindow(limit int) (*ratewindow.Window[string], *clock) {
	c := newClock()
	return ratewindow.New[string](length, limit, capacity, c.now), c
}

func expect(t *testing.T, what string, got, want int) {
	t.Helper()
	if got != want {
		t.Errorf("%s: %d calls allowed, want %d", what, got, want)
	}
}

func TestAllowEnforcesTheLimit(t *testing.T) {
	w, c := newWindow(8)
	expect(t, "a burst", allowed(w, "a", 20), 8)
	c.advance(length - time.Second)
	expect(t, "later in the same window", allowed(w, "a", 5), 0)
}

func TestPreviousWindowWeighsByTheTimeLeft(t *testing.T) {
	cases := []struct {
		name string
		// elapsed is how far into the next window the calls come.
		elapsed time.Duration
		want    int
	}{
		{"at the start all of it counts", 0, 0},
		{"a quarter in, three quarters count", length / 4, 2},
		{"half way, half counts", length / 2, 4},
		{"three quarters in, a quarter counts", 3 * length / 4, 6},
		{"two windows later nothing counts", 2 * length, 8},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, c := newWindow(8)
			expect(t, "the first window", allowed(w, "a", 8), 8)
			c.advance(length + tc.elapsed)
			expect(t, tc.name, allowed(w, "a", 20), tc.want)
		})
	}
}

func TestWindowsAreAlignedToTheEpoch(t *testing.T) {
	w, c := newWindow(8)
	// The first call comes late in its window: the next one starts 10 s later, not a whole length later.
	c.advance(length - 10*time.Second)
	expect(t, "the end of a window", allowed(w, "a", 8), 8)
	c.advance(10*time.Second + length/2)
	expect(t, "half way into the next window", allowed(w, "a", 20), 4)
}

func TestRefusedCallsAreNotCounted(t *testing.T) {
	w, c := newWindow(8)
	expect(t, "a burst with many refused calls", allowed(w, "a", 1000), 8)
	c.advance(length + length/2)
	expect(t, "half way into the next window", allowed(w, "a", 20), 4)
}

func TestKeysAreIndependent(t *testing.T) {
	w, c := newWindow(8)
	expect(t, "the first key", allowed(w, "a", 20), 8)
	expect(t, "the second key", allowed(w, "b", 20), 8)
	c.advance(length + length/2)
	expect(t, "a key with a previous window", allowed(w, "a", 20), 4)
	expect(t, "a key with none", allowed(w, "c", 20), 8)
}

func TestSteadyTrafficBelowTheLimitIsNeverRefused(t *testing.T) {
	// Steady traffic of up to 590 calls a minute is never refused, for a limit of 600: here 590 a minute, the most the
	// bound covers, over 30 windows. The nanosecond rounds the step up, so that no minute holds more.
	const step = length/590 + time.Nanosecond
	w, c := newWindow(600)
	for elapsed := time.Duration(0); elapsed < 30*length; elapsed += step {
		if !w.Allow("a") {
			t.Fatalf("refused after %s of steady traffic", elapsed)
		}
		c.advance(step)
	}
}

func TestClockJumpForwardAndBackDoesNotLockOutPastTheNextWindow(t *testing.T) {
	w, c := newWindow(8)
	c.advance(length / 2)
	expect(t, "before the jump", allowed(w, "a", 20), 8)
	c.advance(time.Hour)
	expect(t, "after the jump forward", allowed(w, "a", 20), 8)
	c.advance(-time.Hour)
	// The calls of the rest of this window and of the next may be refused.
	allowed(w, "a", 20)
	c.advance(length)
	allowed(w, "a", 20)
	// The start of the window after the next one.
	c.advance(length / 2)
	if !w.Allow("a") {
		t.Error("still refused after the window that follows the jump back")
	}
}
