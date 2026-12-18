// Package ledger holds the pure rules of the append-only evidence ledger: the canonical JSON of a
// payload, the hashed envelope of an event and the hash chain.
//
// The reference is server/ledger/canonical.ts. Every function here must give the same bytes as its
// TypeScript counterpart, because one byte of difference breaks every stored chain.
package ledger

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// EnvelopeVersion is the version of the hashed envelope; bump it if the envelope fields change.
const EnvelopeVersion = 1

// ErrNonFinite is returned for a number that is NaN, infinite, or too large for a float64.
var ErrNonFinite = errors.New("canonical json: non-finite number")

// ErrUnsupported is returned for a value that is not a JSON value.
var ErrUnsupported = errors.New("canonical json: unsupported value")

// EnvelopeMeta is what the hash of an event binds besides the payload: who, where, what, when.
type EnvelopeMeta struct {
	TenantID      string
	ProjectID     string
	EnvironmentID string
	Seq           int64
	Kind          string
	// ReceivedAt is ISO 8601 UTC with milliseconds (for example 2026-01-02T03:04:05.678Z).
	ReceivedAt string
}

// CanonicalJSON returns the canonical JSON of a JSON value: object keys sorted by UTF-16 code
// units, no whitespace, strings and numbers written as JavaScript's JSON.stringify writes them.
//
// The value is a tree as encoding/json decodes into any: nil, bool, string, float64, json.Number,
// []any and map[string]any. The ints int and int64 are accepted too. Numbers are converted to
// float64, as JavaScript does, so an integer above 2^53 loses precision exactly as it does there.
// A JavaScript undefined has no Go value, so it cannot appear; any other type returns
// ErrUnsupported. A non-finite number returns ErrNonFinite.
//
// Strings are UTF-8, so an unpaired surrogate (which JSON.parse keeps) cannot be represented. A
// key or string value that is not valid UTF-8 returns ErrUnsupported, because its canonical form
// would not be unique. A json.Number must follow the JSON number grammar of RFC 8259, or it
// returns ErrUnsupported.
func CanonicalJSON(value any) (string, error) {
	var b strings.Builder
	if err := writeValue(&b, value); err != nil {
		return "", err
	}
	return b.String(), nil
}

func writeValue(b *strings.Builder, value any) error {
	switch v := value.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(v))
	case string:
		if !utf8.ValidString(v) {
			return fmt.Errorf("%w: string is not valid UTF-8", ErrUnsupported)
		}
		writeString(b, v)
	case []any:
		return writeArray(b, v)
	case map[string]any:
		return writeObject(b, v)
	default:
		return writeNumber(b, value)
	}
	return nil
}

func writeArray(b *strings.Builder, items []any) error {
	b.WriteByte('[')
	for i, item := range items {
		if i > 0 {
			b.WriteByte(',')
		}
		if err := writeValue(b, item); err != nil {
			return err
		}
	}
	b.WriteByte(']')
	return nil
}

func writeObject(b *strings.Builder, members map[string]any) error {
	keys := make([]string, 0, len(members))
	for key := range members {
		if !utf8.ValidString(key) {
			return fmt.Errorf("%w: key is not valid UTF-8", ErrUnsupported)
		}
		keys = append(keys, key)
	}
	slices.SortFunc(keys, compareUTF16)
	b.WriteByte('{')
	for i, key := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		writeString(b, key)
		b.WriteByte(':')
		if err := writeValue(b, members[key]); err != nil {
			return err
		}
	}
	b.WriteByte('}')
	return nil
}

// compareUTF16 orders two strings by UTF-16 code units, as JavaScript's default sort does. It
// differs from the UTF-8 byte order only for a character above U+FFFF against one in
// U+E000..U+FFFF.
func compareUTF16(a, b string) int {
	for a != "" && b != "" {
		ra, na := utf8.DecodeRuneInString(a)
		rb, nb := utf8.DecodeRuneInString(b)
		if ra != rb {
			if ua, ub := firstUnit(ra), firstUnit(rb); ua != ub {
				return int(ua) - int(ub)
			}
			return int(ra) - int(rb) // same high surrogate: the low surrogate decides
		}
		a, b = a[na:], b[nb:]
	}
	return len(a) - len(b)
}

// firstUnit is the first UTF-16 code unit of a rune.
func firstUnit(r rune) rune {
	if r >= 0x10000 {
		return 0xD800 + (r-0x10000)>>10
	}
	return r
}

// jsonNumber is the number grammar of RFC 8259.
var jsonNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

const hexDigits = "0123456789abcdef"

// writeString writes a JSON string as JSON.stringify does: only the quote, the backslash and the
// control characters below U+0020 are escaped.
func writeString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20:
			b.WriteString(`\u00`)
			b.WriteByte(hexDigits[r>>4])
			b.WriteByte(hexDigits[r&0xF])
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
}

func writeNumber(b *strings.Builder, value any) error {
	var f float64
	switch v := value.(type) {
	case float64:
		f = v
	case int:
		f = float64(v)
	case int64:
		f = float64(v)
	case json.Number:
		if !jsonNumber.MatchString(string(v)) {
			return fmt.Errorf("%w: %q", ErrUnsupported, string(v))
		}
		parsed, err := strconv.ParseFloat(string(v), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return fmt.Errorf("%w: %q", ErrUnsupported, string(v))
		}
		f = parsed // on ErrRange this is +-Inf, which formatNumber rejects
	default:
		return fmt.Errorf("%w: %T", ErrUnsupported, value)
	}
	text, err := formatNumber(f)
	if err != nil {
		return err
	}
	b.WriteString(text)
	return nil
}

// formatNumber writes a float64 as ECMAScript Number::toString does: the shortest digits that
// round-trip, positional for exponents -7 < e < 21, scientific otherwise, and -0 as "0".
func formatNumber(f float64) (string, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "", ErrNonFinite
	}
	if f == 0 {
		return "0", nil
	}
	sign := ""
	if f < 0 {
		sign, f = "-", -f
	}
	// 'e' format with the shortest precision: d[.ddd]e[+-]xx
	sci := strconv.FormatFloat(f, 'e', -1, 64)
	mantissa, expText, _ := strings.Cut(sci, "e")
	exp, err := strconv.Atoi(expText)
	if err != nil {
		return "", err
	}
	digits := strings.Replace(mantissa, ".", "", 1)
	return sign + layoutDigits(digits, exp+1), nil
}

// layoutDigits places the decimal point: the value is 0.digits * 10^n, with n = point position.
func layoutDigits(digits string, n int) string {
	k := len(digits)
	switch {
	case k <= n && n <= 21:
		return digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return "0." + strings.Repeat("0", -n) + digits
	}
	e := n - 1
	expSign := "+"
	if e < 0 {
		expSign, e = "-", -e
	}
	mant := digits[:1]
	if k > 1 {
		mant += "." + digits[1:]
	}
	return mant + "e" + expSign + strconv.Itoa(e)
}

// SHA256Hex returns the lowercase hex SHA-256 of the UTF-8 bytes of the given texts, in order.
func SHA256Hex(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		h.Write([]byte(part))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ContentHash returns the content hash of a payload, given its canonical JSON.
func ContentHash(canonicalPayload string) string {
	return SHA256Hex(canonicalPayload)
}

// EnvelopeCanonical returns the canonical JSON of the envelope {v, tenant, project, environment,
// seq, kind, receivedAt, payload}. It is built from the already canonical payload text, so a big
// payload is serialized once. The keys are written in canonical (sorted) order.
func EnvelopeCanonical(meta EnvelopeMeta, canonicalPayload string) string {
	var b strings.Builder
	b.WriteString(`{"environment":`)
	writeString(&b, meta.EnvironmentID)
	b.WriteString(`,"kind":`)
	writeString(&b, meta.Kind)
	b.WriteString(`,"payload":`)
	b.WriteString(canonicalPayload)
	b.WriteString(`,"project":`)
	writeString(&b, meta.ProjectID)
	b.WriteString(`,"receivedAt":`)
	writeString(&b, meta.ReceivedAt)
	b.WriteString(`,"seq":`)
	b.WriteString(strconv.FormatInt(meta.Seq, 10))
	b.WriteString(`,"tenant":`)
	writeString(&b, meta.TenantID)
	b.WriteString(`,"v":`)
	b.WriteString(strconv.Itoa(EnvelopeVersion))
	b.WriteByte('}')
	return b.String()
}

// ChainHash returns the hash of a ledger event: the hex SHA-256 of prevHash followed by the
// canonical envelope. The first event of a chain has an empty prevHash.
func ChainHash(prevHash, canonicalEnvelope string) string {
	return SHA256Hex(prevHash, canonicalEnvelope)
}
