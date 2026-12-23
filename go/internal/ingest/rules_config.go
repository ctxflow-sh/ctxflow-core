package ingest

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Fixed limits of an ingest request. A request over one of them is refused (413) or rejected (400).
const (
	// maxValueDepth is the deepest nesting of AnyValue (array and key-value list levels) that is accepted.
	maxValueDepth = 32
	// maxSpans is the most spans in one request.
	maxSpans = 20_000
	// maxEvents and maxLinks are the most span events, and links, in one request.
	maxEvents = 200_000
	maxLinks  = 200_000
	// maxScores is the most scores one request gives by its evaluation events: they are written in the append
	// transaction, so more would hold up the other requests of the environment.
	maxScores = 1_000
	// maxAttributes is the most attribute entries (all levels, all lists) in one request.
	maxAttributes = 200_000
	// maxResourceScopes is the most resourceSpans plus scopeSpans (and resource and scope headers) in one request.
	maxResourceScopes = 1_000
	// maxRawElements is the most messages and containers of one request, counted before decoding: 3 per attribute
	// entry, one per event and per link, 5 per span, plus 50,000 for the resource, scope and wrapper levels.
	maxRawElements = 3*maxAttributes + maxEvents + maxLinks + 5*maxSpans + 50_000
	// defaultMaxBodyBytes is the default body size of an ingest request, also after decompression.
	defaultMaxBodyBytes = 5 * 1024 * 1024

	// The limits of one attribute list (the OTel SDK defaults where there is one).
	attributesPerList = 128
	keyChars          = 256
	valueChars        = 8192
	listItems         = 10_000
)

// Limits are the size limits of an ingest request that an operator may lower.
type Limits struct {
	// MaxBodyBytes is the most bytes of a request body, also after decompression.
	MaxBodyBytes int64
	// MaxEvents and MaxLinks are the most span events, and links, in one request.
	MaxEvents int
	MaxLinks  int
	// MaxScores is the most scores the evaluation events of a request give; the ones over it are counted as ignored.
	MaxScores int
	// MaxElements is the most raw elements (messages and containers) in one request.
	MaxElements int
}

// DefaultLimits are the limits with nothing configured.
func DefaultLimits() Limits {
	return Limits{MaxBodyBytes: defaultMaxBodyBytes, MaxEvents: maxEvents, MaxLinks: maxLinks, MaxScores: maxScores, MaxElements: maxRawElements}
}

// ParseLimits reads CTXFLOW_INGEST_MAX_BODY_BYTES, _MAX_EVENTS, _MAX_LINKS, _MAX_SCORES and _MAX_ELEMENTS. An unset or empty one
// keeps the default; the events, links, scores and elements may only be lowered. A value that is not a whole number in range
// is an error that names it, so a mistyped limit never becomes another.
func ParseLimits(getenv func(string) string) (Limits, error) {
	l := DefaultLimits()
	var errs []string
	read := func(name string, fallback, upper int64) int64 {
		text := strings.TrimSpace(getenv(name))
		if text == "" {
			return fallback
		}
		f, ok := jsNumber(text)
		v := int64(f)
		if !ok || f != math.Trunc(f) || f < 1 || f > float64(upper) {
			errs = append(errs, fmt.Sprintf("%s must be a whole number from 1 to %d, or empty for the default of %d (got %q)", name, upper, fallback, text))
			return fallback
		}
		return v
	}
	l.MaxBodyBytes = read("CTXFLOW_INGEST_MAX_BODY_BYTES", defaultMaxBodyBytes, math.MaxInt64)
	l.MaxEvents = int(read("CTXFLOW_INGEST_MAX_EVENTS", maxEvents, maxEvents))
	l.MaxLinks = int(read("CTXFLOW_INGEST_MAX_LINKS", maxLinks, maxLinks))
	l.MaxScores = int(read("CTXFLOW_INGEST_MAX_SCORES", maxScores, maxScores))
	l.MaxElements = int(read("CTXFLOW_INGEST_MAX_ELEMENTS", maxRawElements, maxRawElements))
	if len(errs) > 0 {
		return Limits{}, fmt.Errorf("%s", strings.Join(errs, "\n"))
	}
	return l, nil
}

// jsNumber reads text like Number() of JavaScript for a decimal: `1e6` and `1000.0` are numbers; false for text that
// is not a finite number.
func jsNumber(text string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false
	}
	return f, true
}
