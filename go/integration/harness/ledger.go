package harness

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// EventRow is a row of the evidence ledger (evidence_event).
type EventRow struct {
	Seq         int             `db:"seq"`
	Kind        string          `db:"kind"`
	ReceivedAt  time.Time       `db:"received_at"`
	EventTime   *time.Time      `db:"event_time"`
	TraceID     *string         `db:"trace_id"`
	SpanID      *string         `db:"span_id"`
	ContentHash string          `db:"content_hash"`
	Payload     json.RawMessage `db:"payload"`
	Hash        string          `db:"hash"`
	PrevHash    *string         `db:"prev_hash"`
	RedactedAt  *time.Time      `db:"redacted_at"`
}

// Events reads the ledger rows of an environment in chain order.
func Events(t testing.TB, tenant Tenant) []EventRow {
	t.Helper()
	return Rows[EventRow](t, `select seq::int as seq, kind, received_at, event_time, trace_id, span_id,
		content_hash, payload, hash, prev_hash, redacted_at from evidence_event where environment_id = $1 order by seq`, tenant.EnvironmentID)
}

// SHA256Hex is the lower-case hex sha256 of text.
func SHA256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// CanonicalJSON is the canonical text of a decoded JSON value: keys sorted by UTF-16 code unit, no whitespace, strings
// and numbers as JSON.stringify writes them (numbers as in the decoded value: use json.Number). Strings come from
// encoding/json, which differs from JSON.stringify for invalid UTF-8 and for U+2028 and U+2029: the test fails on a
// string with either, rather than compute another text than the server.
func CanonicalJSON(t testing.TB, v any) string {
	t.Helper()
	var b strings.Builder
	writeCanonical(t, &b, v)
	return b.String()
}

func writeCanonical(t testing.TB, b *strings.Builder, v any) {
	t.Helper()
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return compareUTF16(keys[i], keys[j]) < 0 })
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(jsonText(t, k))
			b.WriteByte(':')
			writeCanonical(t, b, x[k])
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			writeCanonical(t, b, e)
		}
		b.WriteByte(']')
	default:
		b.WriteString(jsonText(t, v))
	}
}

// jsonText is v as JSON text, with no HTML escaping (as JSON.stringify writes it).
func jsonText(t testing.TB, v any) string {
	t.Helper()
	if text, ok := v.(string); ok && (!utf8.ValidString(text) || strings.ContainsAny(text, "\u2028\u2029")) {
		t.Fatalf("canonical JSON of %q: not computed the way the server does", text)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatalf("encode %v: %v", v, err)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

// compareUTF16 orders two strings by UTF-16 code unit, as JavaScript sorts keys.
func compareUTF16(a, b string) int {
	ua, ub := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			return int(ua[i]) - int(ub[i])
		}
	}
	return len(ua) - len(ub)
}

// decodeNumbers decodes JSON keeping numbers as json.Number, so that the canonical text keeps them as sent.
func decodeNumbers(t testing.TB, raw []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	return v
}

// ContentHash is the hash the ledger keeps of a payload: sha256 of its canonical JSON.
func ContentHash(t testing.TB, payload json.RawMessage) string {
	t.Helper()
	return SHA256Hex(CanonicalJSON(t, decodeNumbers(t, payload)))
}

// EventHash is the hash of a row by the ledger formula, given the hash of the previous row ("" for the first).
func EventHash(t testing.TB, row EventRow, previous string, tenant Tenant) string {
	t.Helper()
	envelope := map[string]any{
		"environment": tenant.EnvironmentID,
		"kind":        row.Kind,
		"payload":     decodeNumbers(t, row.Payload),
		"project":     tenant.ProjectID,
		"receivedAt":  ISOText(row.ReceivedAt),
		"seq":         json.Number(strconv.Itoa(row.Seq)),
		"tenant":      tenant.TenantID,
		"v":           json.Number("1"),
	}
	return SHA256Hex(previous + CanonicalJSON(t, envelope))
}

// AssertChain checks that rows are a valid chain of tenant from seq 1: gapless seq, prev_hash linkage, content_hash
// and hash against the ledger formula.
func AssertChain(t testing.TB, rows []EventRow, tenant Tenant) {
	t.Helper()
	previous := ""
	for i, row := range rows {
		if row.Seq != i+1 {
			t.Errorf("seq of row %d is %d", i, row.Seq)
		}
		wantPrev := &previous
		if previous == "" {
			wantPrev = nil
		}
		if (row.PrevHash == nil) != (wantPrev == nil) || (wantPrev != nil && *row.PrevHash != *wantPrev) {
			t.Errorf("prev_hash of seq %d is %v, want %v", row.Seq, row.PrevHash, wantPrev)
		}
		if want := ContentHash(t, row.Payload); row.ContentHash != want {
			t.Errorf("content_hash of seq %d is %s, want %s", row.Seq, row.ContentHash, want)
		}
		if want := EventHash(t, row, previous, tenant); row.Hash != want {
			t.Errorf("hash of seq %d is %s, want %s", row.Seq, row.Hash, want)
		}
		previous = row.Hash
	}
}

// VerifyBody is the answer of GET /api/v1/environments/{id}/chain/verify (LedgerVerifyBody). Floor and Error are nil
// when the server leaves them out.
type VerifyBody struct {
	OK      bool         `json:"ok"`
	Checked int          `json:"checked"`
	Floor   *int         `json:"floor"`
	Error   *VerifyError `json:"error"`
}

// VerifyError is the first failure of a chain verify.
type VerifyError struct {
	Seq    int    `json:"seq"`
	Reason string `json:"reason"`
}

// ChainHead is a row of evidence_chain_head: the last seq and hash of an environment.
type ChainHead struct {
	Seq  int    `db:"seq"`
	Hash string `db:"hash"`
}

// HeadOf reads the chain head of an environment.
func HeadOf(t testing.TB, tenant Tenant) ChainHead {
	t.Helper()
	return One[ChainHead](t, `select seq::int as seq, hash from evidence_chain_head where environment_id = $1`, tenant.EnvironmentID)
}
