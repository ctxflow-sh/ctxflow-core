package main

import (
	"math"
	"strconv"
	"strings"
)

// rng is a deterministic random source (mulberry32). The same seed always gives the same sequence, so the
// sample never depends on the wall clock.
type rng struct {
	state uint32
}

func newRng(seed uint32) *rng {
	return &rng{state: seed}
}

// next returns a float in [0, 1).
func (r *rng) next() float64 {
	r.state += 0x6d2b79f5
	t := r.state
	t = (t ^ t>>15) * (t | 1)
	t ^= t + (t^t>>7)*(t|61)
	return float64(t^t>>14) / 4294967296
}

// intIn returns an integer in [low, high].
func (r *rng) intIn(low, high int) int {
	return low + int(math.Floor(r.next()*float64(high-low+1)))
}

// hex returns a lowercase hex string of length characters.
func (r *rng) hex(length int) string {
	var sb strings.Builder
	for range length {
		sb.WriteString(strconv.FormatInt(int64(r.intIn(0, 15)), 16))
	}
	return sb.String()
}
