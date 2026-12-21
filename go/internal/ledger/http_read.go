package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

const ledgerTag = "Ledger"

// HeadBody is the last event of the chain; the hash is null for an empty chain.
type HeadBody struct {
	Seq  int64   `json:"seq" minimum:"0" doc:"Sequence number of the last event of the chain; 0 for an empty chain."`
	Hash *string `json:"hash" nullable:"true" pattern:"^[0-9a-f]{64}$" doc:"Chain hash of the last event, 64 lowercase hex characters; null for an empty chain."`
}

// FloorBody is the retention floor a cut stored: the chain continues at seq + 1.
type FloorBody struct {
	Seq        int64  `json:"seq" minimum:"0" doc:"Sequence number of the last event the retention cut removed; the chain continues at seq + 1."`
	Hash       string `json:"hash" pattern:"^[0-9a-f]{64}$" doc:"Chain hash of that event, 64 lowercase hex characters."`
	ReceivedAt string `json:"receivedAt" format:"date-time" doc:"When that event was received."`
}

// EventSummaryBody is one event of the ledger without its payload.
type EventSummaryBody struct {
	Seq         int64   `json:"seq" minimum:"1" doc:"Sequence number of the event in the chain of its environment, gapless from 1."`
	Kind        string  `json:"kind" enum:"span,resource,scope" doc:"What the event stores: a span, or a resource or scope shared by the spans that follow."`
	Hash        string  `json:"hash" pattern:"^[0-9a-f]{64}$" doc:"Chain hash of the event, 64 lowercase hex characters: it covers the previous hash and the event."`
	PrevHash    *string `json:"prevHash" nullable:"true" pattern:"^[0-9a-f]{64}$" doc:"Chain hash of the event before; null for the first event of a chain."`
	ContentHash string  `json:"contentHash" pattern:"^[0-9a-f]{64}$" doc:"SHA-256 of the canonical payload, 64 lowercase hex characters."`
	ReceivedAt  string  `json:"receivedAt" format:"date-time" doc:"When ctxflow received the event."`
	EventTime   *string `json:"eventTime" nullable:"true" format:"date-time" doc:"Span events: the start time of the span; null otherwise, and for a tombstone."`
	TraceID     *string `json:"traceId" nullable:"true" doc:"Span events: the OpenTelemetry trace id; null otherwise, and for a tombstone."`
	SpanID      *string `json:"spanId" nullable:"true" doc:"Span events: the OpenTelemetry span id; null otherwise, and for a tombstone."`
	Redacted    bool    `json:"redacted" doc:"True for a tombstone: the payload and the ids of the event were erased."`
}

// EventBody is one event of the ledger with the links of its chain and its payload.
type EventBody struct {
	EventSummaryBody
	NextHash     *string        `json:"nextHash" nullable:"true" pattern:"^[0-9a-f]{64}$" doc:"Chain hash of the event after this one, 64 lowercase hex characters; null at the head."`
	ResourceHash *string        `json:"resourceHash" nullable:"true" pattern:"^[0-9a-f]{64}$" doc:"Span events: content hash of its resource event; null otherwise, and for a tombstone."`
	ScopeHash    *string        `json:"scopeHash" nullable:"true" pattern:"^[0-9a-f]{64}$" doc:"Span events: content hash of its scope event; null otherwise, and for a tombstone."`
	TraceRef     *string        `json:"traceRef" nullable:"true" doc:"Span events: the trace reference that the Traces reads use; null otherwise."`
	SpanRef      *string        `json:"spanRef" nullable:"true" doc:"Span events: the span reference that the Traces reads use; null otherwise."`
	Payload      map[string]any `json:"payload" doc:"The payload as stored; {\"redacted\":true} for a tombstone."`
}

// EventsPageBody is a page of events, newest first.
type EventsPageBody struct {
	Events        []EventSummaryBody      `json:"events" nullable:"false" doc:"The events of the page, newest first."`
	OlderCursor   *string                 `json:"olderCursor" nullable:"true" doc:"Cursor of the next page toward the floor; null when no older event is readable."`
	NewerCursor   *string                 `json:"newerCursor" nullable:"true" doc:"Cursor of the previous page toward the head; null when no newer event is readable."`
	Head          HeadBody                `json:"head" doc:"The head of the chain."`
	Floor         api.Nullable[FloorBody] `json:"floor" doc:"The retention floor a cut stored; null for a chain never cut."`
	RetentionFrom *string                 `json:"retentionFrom" nullable:"true" format:"date-time" doc:"Events received before this time are never returned; null when the environment keeps everything."`
}

// TimelineBucketBody is the events received in [start, end).
type TimelineBucketBody struct {
	Start  string `json:"start" format:"date-time" doc:"Start of the bucket, inclusive."`
	End    string `json:"end" format:"date-time" doc:"End of the bucket, exclusive."`
	Events int64  `json:"events" minimum:"0" doc:"Events received in the bucket, of every kind."`
}

// TimelineBody is the event density of a window of the chain.
type TimelineBody struct {
	From          string                  `json:"from" format:"date-time" doc:"Start of the window: as requested, raised to retentionFrom when earlier."`
	To            string                  `json:"to" format:"date-time" doc:"End of the window, exclusive."`
	Buckets       []TimelineBucketBody    `json:"buckets" nullable:"false" doc:"Buckets of equal width covering [from, to), oldest first; empty when the window ends before the retention start."`
	Head          HeadBody                `json:"head" doc:"The head of the chain."`
	Floor         api.Nullable[FloorBody] `json:"floor" doc:"The retention floor a cut stored; null for a chain never cut."`
	RetentionFrom *string                 `json:"retentionFrom" nullable:"true" format:"date-time" doc:"Events received before this time are never counted; null when the environment keeps everything."`
}

type eventsInput struct {
	EnvironmentID string              `path:"environmentId" minLength:"1" doc:"The environment."`
	Limit         int32               `query:"limit" default:"50" minimum:"1" maximum:"500" doc:"Events per page."`
	At            api.Optional[int64] `query:"at" minimum:"1" doc:"Start the page at this seq and go to older events."`
	AtTime        string              `query:"atTime" format:"date-time" doc:"Start the page at the first event received at or after this time and go to older events."`
	From          string              `query:"from" format:"date-time" doc:"Only events received at or after this time."`
	To            string              `query:"to" format:"date-time" doc:"Only events received before this time."`
	Cursor        string              `query:"cursor" minLength:"1" maxLength:"200" doc:"From a previous response; it cannot be combined with at or atTime."`
}

type eventInput struct {
	EnvironmentID string `path:"environmentId" minLength:"1" doc:"The environment."`
	Seq           int64  `path:"seq" minimum:"1" doc:"Sequence number of the event."`
}

type hashInput struct {
	EnvironmentID string `path:"environmentId" minLength:"1" doc:"The environment."`
	Hash          string `path:"hash" pattern:"^[0-9a-fA-F]{64}$" doc:"Chain hash of the event: 64 hexadecimal characters; upper case is accepted."`
}

type timelineInput struct {
	EnvironmentID string `path:"environmentId" minLength:"1" doc:"The environment."`
	From          string `query:"from" format:"date-time" doc:"Start of the window, inclusive. Defaults to 24 hours before the end of the window."`
	To            string `query:"to" format:"date-time" doc:"End of the window, exclusive. Defaults to now."`
	Buckets       int32  `query:"buckets" default:"100" minimum:"1" maximum:"500" doc:"Number of buckets of equal width."`
}

type (
	eventsOutput   struct{ Body EventsPageBody }
	eventOutput    struct{ Body EventBody }
	timelineOutput struct{ Body TimelineBody }
)

func headBody(h Head) HeadBody { return HeadBody(h) }

func floorBody(f *Floor) api.Nullable[FloorBody] {
	if f == nil {
		return api.Nullable[FloorBody]{}
	}
	return api.Some(FloorBody{Seq: f.Seq, Hash: f.Hash, ReceivedAt: wire.ISO(f.ReceivedAt)})
}

func summaryBody(e EventSummary) EventSummaryBody {
	return EventSummaryBody{
		Seq: e.Seq, Kind: e.Kind, Hash: e.Hash, PrevHash: e.PrevHash, ContentHash: e.ContentHash,
		ReceivedAt: wire.ISO(e.ReceivedAt), EventTime: wire.ISOPtr(e.EventTime), TraceID: e.TraceID, SpanID: e.SpanID, Redacted: e.Redacted,
	}
}

func eventBody(e Event) (EventBody, error) {
	payload := map[string]any{}
	dec := json.NewDecoder(bytes.NewReader(e.Payload))
	dec.UseNumber() // keep numbers as they are stored: a float64 would round a large integer
	if err := dec.Decode(&payload); err != nil {
		return EventBody{}, err
	}
	return EventBody{
		EventSummaryBody: summaryBody(e.EventSummary), NextHash: e.NextHash, ResourceHash: e.ResourceHash, ScopeHash: e.ScopeHash,
		TraceRef: e.TraceRef, SpanRef: e.SpanRef, Payload: payload,
	}, nil
}

func pageBody(p EventsPage) EventsPageBody {
	events := make([]EventSummaryBody, len(p.Events))
	for i, e := range p.Events {
		events[i] = summaryBody(e)
	}
	return EventsPageBody{
		Events: events, OlderCursor: p.OlderCursor, NewerCursor: p.NewerCursor, Head: headBody(p.Head), Floor: floorBody(p.Floor),
		RetentionFrom: wire.ISOPtr(p.RetentionFrom),
	}
}

func timelineBody(t Timeline) TimelineBody {
	buckets := make([]TimelineBucketBody, len(t.Buckets))
	for i, b := range t.Buckets {
		buckets[i] = TimelineBucketBody{Start: wire.ISO(b.Start), End: wire.ISO(b.End), Events: b.Events}
	}
	return TimelineBody{
		From: wire.ISO(t.From), To: wire.ISO(t.To), Buckets: buckets, Head: headBody(t.Head), Floor: floorBody(t.Floor),
		RetentionFrom: wire.ISOPtr(t.RetentionFrom),
	}
}

// readOperation is the declaration the four ledger reads share: public, done, project scope, an MCP tool.
func readOperation(id, path, summary, description, mcp string) api.Operation {
	return api.Operation{
		ID: id, Method: http.MethodGet, Path: path, Tags: []string{ledgerTag}, Summary: summary, Description: description,
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject,
		MCP: &api.MCP{Expose: true, Description: mcp}, Errors: []apierr.Code{apierr.NotFound, apierr.Validation},
	}
}

// registerReads declares the reads of the ledger viewer on a.
func registerReads(a *api.API, s *Service) {
	api.Register(a, readOperation("listLedgerEvents", "/environments/{environmentId}/ledger/events",
		"Events of the evidence ledger of an environment",
		"Newest first, with the hash and the previous hash of each event, the head of the chain and the retention floor. "+
			"Without `at`, `atTime` or `cursor` the page starts at the head. `olderCursor` continues toward the floor and `newerCursor` "+
			"toward the head. `from` (inclusive) and `to` (exclusive) keep only events received in the window. Events received before "+
			"the retention start, at or below the stored floor, or of a trace with a pending end-user erasure are never returned. "+
			"The ledger never stores content text.",
		"Use it to browse the tamper-evident ledger of an environment: what was received and when, in which order, and how the hashes link."),
		guard.Can("environment", "read"), func(ctx context.Context, t guard.Tenant, in *eventsInput) (*eventsOutput, error) {
			raw := RawEventsQuery{Limit: in.Limit, AtTime: in.AtTime, From: in.From, To: in.To, Cursor: in.Cursor}
			if in.At.IsSet {
				raw.At = &in.At.Value
			}
			page, err := s.ListEvents(ctx, t.TenantID, t.ProjectID, in.EnvironmentID, raw)
			if err != nil {
				return nil, err
			}
			return &eventsOutput{Body: pageBody(page)}, nil
		})

	api.Register(a, readOperation("getLedgerEvent", "/environments/{environmentId}/ledger/events/{seq}",
		"One event of the evidence ledger by seq",
		"The event with its hash links (previous and next), the content hashes of its resource and scope, the trace and span refs "+
			"and the stored payload. 404 when the seq does not exist or is not readable (see `listLedgerEvents`).",
		"Use it to open one ledger event by its sequence number."),
		guard.Can("environment", "read"), func(ctx context.Context, t guard.Tenant, in *eventInput) (*eventOutput, error) {
			return eventResult(s.GetEvent(ctx, t.TenantID, t.ProjectID, in.EnvironmentID, in.Seq))
		})

	api.Register(a, readOperation("findLedgerEvent", "/environments/{environmentId}/ledger/hashes/{hash}",
		"One event of the evidence ledger by hash",
		"Same answer as `getLedgerEvent`, found by the hash of the event. The hash is 64 hexadecimal characters; upper case is accepted.",
		"Use it to open one ledger event by its hash."),
		guard.Can("environment", "read"), func(ctx context.Context, t guard.Tenant, in *hashInput) (*eventOutput, error) {
			return eventResult(s.FindEvent(ctx, t.TenantID, t.ProjectID, in.EnvironmentID, in.Hash))
		})

	api.Register(a, readOperation("getLedgerTimeline", "/environments/{environmentId}/ledger/timeline",
		"Event density of the evidence ledger of an environment",
		"The events received in `[from, to)` (the last 24 hours when `from` and `to` are missing), counted in `buckets` buckets of equal width (whole milliseconds), oldest first; a window shorter than `buckets` milliseconds gets one bucket per millisecond. `from` is raised to the "+
			"retention start when it is earlier. Every kind of event counts, and so do events of traces with a pending erasure: a count "+
			"reveals no content.",
		"Use it to see when events were received over a period, for example to pick a time to browse from."),
		guard.Can("environment", "read"), func(ctx context.Context, t guard.Tenant, in *timelineInput) (*timelineOutput, error) {
			tl, err := s.Timeline(ctx, t.TenantID, t.ProjectID, in.EnvironmentID, in.From, in.To, int(in.Buckets))
			if err != nil {
				return nil, err
			}
			return &timelineOutput{Body: timelineBody(tl)}, nil
		})
}

func eventResult(e Event, err error) (*eventOutput, error) {
	if err != nil {
		return nil, err
	}
	body, err := eventBody(e)
	if err != nil {
		return nil, err
	}
	return &eventOutput{Body: body}, nil
}
