package projection

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jsnum"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// Value helpers shared by the unpackers: untrusted attribute values are checked here, so every dialect applies the
// same bounds.

// sparseDocIndex is how far a document index may run ahead of the attributes of its span. A list is built by position,
// so one key with a huge index would build a huge list; a list with no gaps always fits.
const sparseDocIndex = 10_000

var (
	docIndexRe = regexp.MustCompile(`^(0|[1-9]\d{0,8})$`)
	sha256Hex  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	digitsRe   = regexp.MustCompile(`^\d+$`)
	intTextRe  = regexp.MustCompile(`^-?\d+$`)
)

// docIndex is the document index of a key segment: a canonical decimal below the number of attributes of the span, or
// below sparseDocIndex.
func docIndex(text string, attributes int) (int, bool) {
	if !docIndexRe.MatchString(text) {
		return 0, false
	}
	n, err := strconv.Atoi(text)
	if err != nil || n >= max(sparseDocIndex, attributes) {
		return 0, false
	}
	return n, true
}

// tokenCount is a count (tokens): a safe integer of 0 or more.
func tokenCount(n float64, ok bool) (int64, bool) {
	if !ok || !isSafeInteger(n) || n < 0 {
		return 0, false
	}
	return int64(n), true
}

// nonEmpty is the string, absent when it is absent or empty.
func nonEmpty(s string, ok bool) (string, bool) {
	if !ok || s == "" {
		return "", false
	}
	return s, true
}

// text is the non-empty string value of a key.
func (a *Attributes) text(key string) (string, bool) { return nonEmpty(a.str(key)) }

// maxNameBytes is the longest display name (step, pipeline) stored, in UTF-8 bytes.
const maxNameBytes = 512

const ellipsis = "…"

// boundName is a step or pipeline name cut to maxNameBytes at a code point boundary, with a trailing `…` when it was
// cut.
func boundName(name string) string {
	if len(name) <= maxNameBytes {
		return name
	}
	budget := maxNameBytes - len(ellipsis)
	used := 0
	var b strings.Builder
	for _, r := range name {
		size := utf8.RuneLen(r)
		if used+size > budget {
			break
		}
		used += size
		b.WriteRune(r)
	}
	return b.String() + ellipsis
}

// positiveInt32Of is the value of a key when it is a whole number from 1 that fits an integer column. tooLarge
// reports a whole number above the column range.
func positiveInt32Of(a *Attributes, key string) (value int32, ok, tooLarge bool) {
	n, found := a.number(key)
	if !found || !isSafeInteger(n) || n < 1 {
		return 0, false, false
	}
	if n > math.MaxInt32 {
		return 0, false, true
	}
	return int32(n), true, false
}

// attemptOf is `ctxflow.step.attempt` when it is a whole number from 1 that fits the column. A whole number above the
// column range is not stored and its key is reported in ignored.
func attemptOf(a *Attributes) (attempt int32, ok bool, ignored []string) {
	attempt, ok, tooLarge := positiveInt32Of(a, semconv.StepAttempt)
	if tooLarge {
		ignored = []string{semconv.StepAttempt}
	}
	return attempt, ok, ignored
}

// statusOfCode is `ok`, `error` or `unset` from an OTLP status code.
func statusOfCode(code int) string {
	switch code {
	case 1:
		return "ok"
	case 2:
		return "error"
	}
	return "unset"
}

const unknownMCPServer = "Unknown server"

// mcpServerName is the server of an MCP call by side: a server span names itself by its `service.name`, a client
// span by the address it called (`host[:port]`). Nil for a client span with no address.
func mcpServerName(side string, service, address *string, port *int) *string {
	if side == "server" {
		if service == nil || strings.HasPrefix(*service, "unknown_service") {
			return new(unknownMCPServer)
		}
		return service
	}
	if address == nil {
		return nil
	}
	if port == nil {
		return address
	}
	return new(*address + ":" + strconv.Itoa(*port))
}

// textPtr is the non-empty string value of a key, nil when it is absent or empty.
func (a *Attributes) textPtr(key string) *string {
	if v, ok := a.text(key); ok {
		return &v
	}
	return nil
}

// keyPtr is a bounded key of the non-empty string value of a key, nil when there is none.
func (a *Attributes) keyPtr(key string) *string {
	if v, ok := a.text(key); ok {
		return new(wire.BoundKey(v))
	}
	return nil
}

// sliceUTF16 is s.slice(0, n) of JavaScript, n counted in UTF-16 code units. A surrogate pair that the cut splits
// leaves a lone surrogate there, which the database driver sends as U+FFFD.
func sliceUTF16(s string, n int) string {
	if wire.UTF16Len(s) <= n {
		return s
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		size := 1
		if r >= 0x10000 {
			size = 2
		}
		if used+size > n {
			if used < n {
				b.WriteRune(utf8.RuneError)
			}
			break
		}
		used += size
		b.WriteRune(r)
	}
	return b.String()
}

// maxMicros is the first microsecond Postgres cannot read from an ISO string with a four digit year (year 10000).
var maxMicros = big.NewInt(253_402_300_800_000_000)

var (
	bigThousand    = big.NewInt(1000)
	bigMillion     = big.NewInt(1_000_000)
	maxSafeInteger = big.NewInt(jsnum.MaxSafeInteger)
)

// parseNano reads a nanosecond count: a text of digits of any length.
func parseNano(text string) (*big.Int, bool) {
	if !digitsRe.MatchString(text) {
		return nil, false
	}
	return new(big.Int).SetString(text, 10)
}

// timestampOf is an OTLP nanosecond timestamp as RFC 3339 UTC text with microseconds. Absent when it is not a
// number, is below 1 ms since the epoch (the span did not say) or is past year 9999.
func timestampOf(nano string) (string, bool) {
	value, ok := parseNano(nano)
	if !ok || value.Cmp(bigMillion) < 0 {
		return "", false
	}
	micros := new(big.Int).Quo(value, bigThousand)
	if micros.Cmp(maxMicros) >= 0 {
		return "", false
	}
	seconds, rest := new(big.Int).QuoRem(micros, bigMillion, new(big.Int))
	return time.Unix(seconds.Int64(), 0).UTC().Format("2006-01-02T15:04:05") + "." + fmt.Sprintf("%06d", rest.Int64()) + "Z", true
}

// strictTime is an RFC 3339 attribute with an explicit offset and an existing date, as UTC text with microseconds; nil
// when it is absent or anything else.
func strictTime(a *Attributes, key string) *string {
	value, err := observedTime(a, key)
	if err != nil || value == nil {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, *value)
	if err != nil || t.UTC().Year() < 1 || t.UTC().Year() > 9999 {
		return nil
	}
	return new(t.UTC().Format("2006-01-02T15:04:05.000000Z"))
}

// duration is the time between two nanosecond timestamps in milliseconds. Absent when either is not a number or is
// zero, the end is before the start, or the difference is not a safe integer.
func duration(start, end string) (float64, bool) {
	a, okA := parseNano(start)
	b, okB := parseNano(end)
	if !okA || !okB || a.Sign() == 0 || b.Sign() == 0 {
		return 0, false
	}
	delta := new(big.Int).Sub(b, a)
	if delta.Sign() < 0 || delta.Cmp(maxSafeInteger) > 0 {
		return 0, false
	}
	return float64(delta.Int64()) / 1e6, true
}

// textValue is the string value of a key, "" when it is absent or empty.
func (a *Attributes) textValue(key string) string {
	v, _ := a.text(key)
	return v
}

// textValueRaw is the string value of a key as it is ("" when absent): `titleOf` takes the raw value.
func (a *Attributes) textValueRaw(key string) string {
	v, _ := a.str(key)
	return v
}

// jsNumberText is String(Number(text)) for a JSON number token.
func jsNumberText(text string) string {
	f := jsNumber(text)
	switch {
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	return jsNumberString(f)
}
