package ledger

import (
	"encoding/json"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The pure rules of a chain verification: one stored row is checked against where the walk stands.

// tombstonePayload is what the database writes in place of the payload of a span row on an end-user erasure. It is
// never a hash input again: the row is checked by its stored hash.
const tombstonePayload = `{"redacted":true}`

// StoredEvent is a stored ledger row as the verification reads it.
type StoredEvent struct {
	Seq         int64
	Kind        string
	ReceivedAt  time.Time
	EventTime   *time.Time
	TraceID     *string
	SpanID      *string
	ContentHash string
	Payload     []byte
	Hash        string
	PrevHash    *string
	RedactedAt  *time.Time
}

// Failure is the first thing a verification found wrong: the seq and why.
type Failure struct {
	Seq    int64
	Reason string
}

// Floor is the retention floor of a chain: the row a retention cut left as its start; verification begins after it.
type Floor struct {
	Seq        int64
	Hash       string
	ReceivedAt time.Time
}

// VerifyState is where a verification stands: the next seq, the hash of the last good row and the contents seen.
// Spans received before lenientUntil may reference a resource or scope that the retention cut deleted (those of the UTC
// day of the retention floor event, while a cut is half done).
type VerifyState struct {
	ExpectedSeq  int64
	PrevHash     *string
	seen         map[string]map[string]bool
	lenientUntil *time.Time
}

// NewVerifyState is the state of a verification that starts after floor (nil: from the first row).
func NewVerifyState(floor *Floor) *VerifyState {
	s := &VerifyState{ExpectedSeq: 1, seen: map[string]map[string]bool{KindResource: {}, KindScope: {}}}
	if floor != nil {
		s.ExpectedSeq = floor.Seq + 1
		hash := floor.Hash
		s.PrevHash = &hash
		until := UTCDayStart(floor.ReceivedAt).Add(24 * time.Hour)
		s.lenientUntil = &until
	}
	return s
}

// ResumeVerifyState is the state of a verification that goes on at seq next, after the row whose hash is prev: floor is
// the retention floor in force (nil: the chain was never cut) and seen the contents stored between the floor and next.
func ResumeVerifyState(floor *Floor, next int64, prev *string, seen SeenContent) *VerifyState {
	s := NewVerifyState(floor)
	s.ExpectedSeq = next
	s.PrevHash = prev
	for _, h := range seen.Resources {
		s.seen[KindResource][h] = true
	}
	for _, h := range seen.Scopes {
		s.seen[KindScope][h] = true
	}
	return s
}

func sameText(a, b *string) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

func sameTime(a, b *time.Time) bool {
	return (a == nil) == (b == nil) && (a == nil || a.Equal(*b))
}

func (s *VerifyState) advance(hash string) {
	s.PrevHash = &hash
	s.ExpectedSeq++
}

// verifyTombstone checks a tombstone: the payload is gone, so the row is not recomputed. Its stored hash stays in the
// chain because the next row's prev_hash must equal it (checked on that row).
func (s *VerifyState) verifyTombstone(row StoredEvent) *Failure {
	canonical := ""
	var payload any
	if json.Unmarshal(row.Payload, &payload) == nil {
		canonical, _ = CanonicalJSON(payload)
	}
	if row.Kind != KindSpan || canonical != tombstonePayload || row.TraceID != nil || row.SpanID != nil || row.EventTime != nil {
		return &Failure{Seq: row.Seq, Reason: "malformed tombstone"}
	}
	s.advance(row.Hash)
	return nil
}

// Verify checks one row against the state; it returns the failure, or nil and moves the state past the row.
func (s *VerifyState) Verify(c Context, row StoredEvent) *Failure {
	bad := func(reason string) *Failure { return &Failure{Seq: row.Seq, Reason: reason} }
	switch {
	case row.Seq != s.ExpectedSeq:
		return &Failure{Seq: s.ExpectedSeq, Reason: "gap in seq"}
	case !sameText(row.PrevHash, s.PrevHash):
		return bad("prev_hash mismatch")
	case row.Kind != KindSpan && row.Kind != KindResource && row.Kind != KindScope:
		return bad("unknown kind")
	case row.RedactedAt != nil:
		return s.verifyTombstone(row)
	}
	var payload any
	if err := json.Unmarshal(row.Payload, &payload); err != nil {
		return bad("payload is not JSON")
	}
	canonical, err := CanonicalJSON(payload)
	if err != nil {
		return bad("payload is not JSON")
	}
	prev := ""
	if s.PrevHash != nil {
		prev = *s.PrevHash
	}
	envelope := EnvelopeCanonical(EnvelopeMeta{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, Seq: row.Seq, Kind: row.Kind,
		ReceivedAt: wire.ISO(row.ReceivedAt),
	}, canonical)
	switch {
	case ChainHash(prev, envelope) != row.Hash:
		return bad("hash mismatch")
	case ContentHash(canonical) != row.ContentHash:
		return bad("content_hash mismatch")
	case !s.columnsMatch(row, payload):
		return bad("indexed columns do not match the payload")
	}
	if row.Kind == KindSpan {
		if f := s.checkRefs(row, payload); f != nil {
			return f
		}
	} else {
		s.seen[row.Kind][row.ContentHash] = true
	}
	s.advance(row.Hash)
	return nil
}

// columnsMatch reports whether the columns derived from the payload are the stored ones.
func (s *VerifyState) columnsMatch(row StoredEvent, payload any) bool {
	if row.Kind != KindSpan {
		return row.TraceID == nil && row.SpanID == nil && row.EventTime == nil
	}
	traceID, spanID, eventTime, err := spanColumns(payload)
	if err != nil {
		return false
	}
	return sameText(row.TraceID, &traceID) && sameText(row.SpanID, &spanID) && sameTime(row.EventTime, eventTime)
}

// checkRefs checks that a span references a resource and a scope stored earlier (and still stored).
func (s *VerifyState) checkRefs(row StoredEvent, payload any) *Failure {
	root, _ := payload.(map[string]any)
	resource, _ := root["resource_hash"].(string)
	scope, _ := root["scope_hash"].(string)
	missing := !s.seen[KindResource][resource] || !s.seen[KindScope][scope]
	if missing && (s.lenientUntil == nil || !row.ReceivedAt.Before(*s.lenientUntil)) {
		return &Failure{Seq: row.Seq, Reason: "span references a missing resource or scope"}
	}
	return nil
}
