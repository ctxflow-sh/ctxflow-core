package harness

import (
	"encoding/json"
	"fmt"
	"net/url"
	"testing"
	"time"
)

// LedgerHead is the head of the chain in the ledger viewer reads.
type LedgerHead struct {
	Seq  int     `json:"seq"`
	Hash *string `json:"hash"`
}

// LedgerFloor is the stored floor of the chain in the ledger viewer reads.
type LedgerFloor struct {
	Seq        int       `json:"seq"`
	Hash       string    `json:"hash"`
	ReceivedAt time.Time `json:"receivedAt"`
}

// LedgerEvent is an event of the ledger viewer reads: the summary of listLedgerEvents and, for getLedgerEvent and
// findLedgerEvent, the links and the payload (they are nil or empty in a summary).
type LedgerEvent struct {
	Seq          int             `json:"seq"`
	Kind         string          `json:"kind"`
	Hash         string          `json:"hash"`
	PrevHash     *string         `json:"prevHash"`
	ContentHash  string          `json:"contentHash"`
	ReceivedAt   time.Time       `json:"receivedAt"`
	EventTime    *time.Time      `json:"eventTime"`
	TraceID      *string         `json:"traceId"`
	SpanID       *string         `json:"spanId"`
	Redacted     bool            `json:"redacted"`
	NextHash     *string         `json:"nextHash"`
	ResourceHash *string         `json:"resourceHash"`
	ScopeHash    *string         `json:"scopeHash"`
	TraceRef     *string         `json:"traceRef"`
	SpanRef      *string         `json:"spanRef"`
	Payload      json.RawMessage `json:"payload"`
}

// LedgerPage is the answer of listLedgerEvents.
type LedgerPage struct {
	Events        []LedgerEvent `json:"events"`
	OlderCursor   *string       `json:"olderCursor"`
	NewerCursor   *string       `json:"newerCursor"`
	Head          LedgerHead    `json:"head"`
	Floor         *LedgerFloor  `json:"floor"`
	RetentionFrom *time.Time    `json:"retentionFrom"`
}

// LedgerBucket is one bucket of the ledger timeline.
type LedgerBucket struct {
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	Events int       `json:"events"`
}

// LedgerTimeline is the answer of getLedgerTimeline.
type LedgerTimeline struct {
	From          time.Time      `json:"from"`
	To            time.Time      `json:"to"`
	Buckets       []LedgerBucket `json:"buckets"`
	Head          LedgerHead     `json:"head"`
	Floor         *LedgerFloor   `json:"floor"`
	RetentionFrom *time.Time     `json:"retentionFrom"`
}

// LedgerPath is the path of a ledger viewer read of the environment: route is "events", "events/<seq>",
// "hashes/<hash>" or "timeline". The query is the pairs name, value.
func LedgerPath(tenant Tenant, route string, pairs ...string) string {
	query := url.Values{}
	for i := 0; i+1 < len(pairs); i += 2 {
		query.Set(pairs[i], pairs[i+1])
	}
	path := tenant.API() + "/ledger/" + route
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return path
}

// LedgerList reads listLedgerEvents (200, the body checked against the contract) with the query pairs.
func LedgerList(t testing.TB, s *Server, cred Credential, tenant Tenant, pairs ...string) LedgerPage {
	t.Helper()
	return OK[LedgerPage](t, Get(t, s, cred, LedgerPath(tenant, "events", pairs...)))
}

// LedgerTimelineOf reads getLedgerTimeline (200, the body checked against the contract) with the query pairs.
func LedgerTimelineOf(t testing.TB, s *Server, cred Credential, tenant Tenant, pairs ...string) LedgerTimeline {
	t.Helper()
	return OK[LedgerTimeline](t, Get(t, s, cred, LedgerPath(tenant, "timeline", pairs...)))
}

// LedgerSeqs lists the seq of each event.
func LedgerSeqs(events []LedgerEvent) []int {
	return Pluck(events, func(e LedgerEvent) int { return e.Seq })
}

// LedgerSummaryOf is the summary a read must give for a ledger row: the fields of the row, as the spec defines them
// (redacted when redacted_at is set). The links and the payload are left empty.
func LedgerSummaryOf(row EventRow) LedgerEvent {
	return LedgerEvent{
		Seq: row.Seq, Kind: row.Kind, Hash: row.Hash, PrevHash: row.PrevHash, ContentHash: row.ContentHash,
		ReceivedAt: row.ReceivedAt, EventTime: row.EventTime, TraceID: row.TraceID, SpanID: row.SpanID, Redacted: row.RedactedAt != nil,
	}
}

// LedgerSummary is event without the links and the payload.
func LedgerSummary(event LedgerEvent) LedgerEvent {
	event.NextHash, event.ResourceHash, event.ScopeHash, event.TraceRef, event.SpanRef, event.Payload = nil, nil, nil, nil, nil, nil
	return event
}

// AssertLedgerEvents checks that events are the summaries of rows, in that order, comparing instants by value.
func AssertLedgerEvents(t testing.TB, what string, events []LedgerEvent, rows []EventRow) {
	t.Helper()
	if len(events) != len(rows) {
		t.Fatalf("%s: %v, want seqs %v", what, LedgerSeqs(events), Pluck(rows, func(r EventRow) int { return r.Seq }))
	}
	for i, row := range rows {
		got, want := LedgerSummary(events[i]), LedgerSummaryOf(row)
		AssertSameNullableTime(t, what+" eventTime", got.EventTime, want.EventTime)
		if !got.ReceivedAt.Equal(want.ReceivedAt) {
			t.Errorf("%s seq %d: receivedAt %v, want %v", what, row.Seq, got.ReceivedAt, want.ReceivedAt)
		}
		got.ReceivedAt, want.ReceivedAt, got.EventTime, want.EventTime = time.Time{}, time.Time{}, nil, nil
		Equal(t, fmt.Sprintf("%s seq %d", what, row.Seq), got, want)
	}
}
