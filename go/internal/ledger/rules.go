package ledger

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The pure rules of an append: how a batch is serialized, deduplicated and hashed before it gets a seq, and how the
// chain rows are built from the head. No I/O.

// Context is the chain identity: where evidence is appended and read.
type Context struct {
	TenantID      string
	ProjectID     string
	EnvironmentID string
}

// BatchSpan is one span; Resource and Scope index into the batch lists. Span holds its ids and times.
type BatchSpan struct {
	Resource int
	Scope    int
	Span     any
}

// Batch is what one request appends: distinct resources and scopes, and the spans that reference them. The payloads
// are JSON trees as encoding/json decodes into any.
type Batch struct {
	Resources []any
	Scopes    []any
	Spans     []BatchSpan
}

// ErrBatchTooLarge means the canonical size of the batch is above MaxBatchCanonicalBytes.
var ErrBatchTooLarge = errors.New("batch is too large")

// MaxBatchCanonicalBytes caps the canonical JSON of one append, so one request cannot hold the chain lock for long.
const MaxBatchCanonicalBytes = 16 * 1024 * 1024

// Event kinds.
const (
	KindSpan     = "span"
	KindResource = "resource"
	KindScope    = "scope"
)

// InsertBatch is the rows per INSERT statement.
const InsertBatch = 500

// maxEndUserBytes is the longest user id the lookup keeps (the erasure search takes ids up to the same size).
const maxEndUserBytes = 1024

// UTCDayStart is the start of the UTC day of at.
func UTCDayStart(at time.Time) time.Time {
	y, m, d := at.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// PreparedEvent is a payload serialized and hashed, ready to get a seq. Built before any lock is taken.
type PreparedEvent struct {
	Kind        string
	Payload     any
	Canonical   string
	ContentHash string
	TraceID     *string
	SpanID      *string
	EventTime   *time.Time
}

var digitsRe = regexp.MustCompile(`^\d+$`)

// spanColumns are the columns of a span event that are derived from its payload (and so must match it).
func spanColumns(payload any) (traceID, spanID string, eventTime *time.Time, err error) {
	root, ok := payload.(map[string]any)
	if !ok {
		return "", "", nil, errors.New("ledger: span payload has no ids")
	}
	span, _ := root["span"].(map[string]any)
	_, hasResource := root["resource_hash"].(string)
	_, hasScope := root["scope_hash"].(string)
	traceID, okTrace := span["traceId"].(string)
	spanID, okSpan := span["spanId"].(string)
	start, okStart := span["startTimeUnixNano"].(string)
	if !hasResource || !hasScope || !okTrace || !okSpan || !okStart || !digitsRe.MatchString(start) {
		return "", "", nil, errors.New("ledger: span payload has no ids")
	}
	if ms, ok := NanosToMillis(start); ok {
		t := time.UnixMilli(ms).UTC()
		eventTime = &t
	}
	return traceID, spanID, eventTime, nil
}

// NanosToMillis is a nanosecond count written in digits, in milliseconds; false when it is not positive or too large.
func NanosToMillis(nanos string) (int64, bool) {
	n, ok := new(big.Int).SetString(nanos, 10)
	if !ok {
		return 0, false
	}
	ms := n.Quo(n, big.NewInt(1_000_000))
	if ms.Sign() <= 0 || !ms.IsInt64() {
		return 0, false
	}
	return ms.Int64(), true
}

// MonthStart is the first instant of the UTC month of at.
func MonthStart(at time.Time) time.Time {
	u := at.UTC()
	return time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func prepareEvent(kind string, payload any) (PreparedEvent, error) {
	canonical, err := CanonicalJSON(payload)
	if err != nil {
		return PreparedEvent{}, fmt.Errorf("ledger: canonical payload: %w", err)
	}
	e := PreparedEvent{Kind: kind, Payload: payload, Canonical: canonical, ContentHash: ContentHash(canonical)}
	if kind == KindSpan {
		traceID, spanID, eventTime, err := spanColumns(payload)
		if err != nil {
			return PreparedEvent{}, err
		}
		e.TraceID, e.SpanID, e.EventTime = &traceID, &spanID, eventTime
	}
	return e, nil
}

// dedupe prepares each payload and keeps one event per distinct content hash; it returns the old-to-new index map.
func dedupe(kind string, payloads []any) (events []PreparedEvent, remap []int, err error) {
	byHash := map[string]int{}
	remap = make([]int, len(payloads))
	for i, payload := range payloads {
		e, err := prepareEvent(kind, payload)
		if err != nil {
			return nil, nil, err
		}
		found, ok := byHash[e.ContentHash]
		if !ok {
			events = append(events, e)
			found = len(events) - 1
			byHash[e.ContentHash] = found
		}
		remap[i] = found
	}
	return events, remap, nil
}

// PreparedBatch is a batch serialized and hashed: the events to append, by kind.
type PreparedBatch struct {
	Resources []PreparedEvent
	Scopes    []PreparedEvent
	Spans     []PreparedEvent
}

// Prepare serializes and hashes a batch: resource events, scope events, then span events. Equal resources and scopes
// (same content hash) become one event. It returns ErrBatchTooLarge over MaxBatchCanonicalBytes.
func Prepare(batch Batch) (PreparedBatch, error) {
	resources, resourceMap, err := dedupe(KindResource, batch.Resources)
	if err != nil {
		return PreparedBatch{}, err
	}
	scopes, scopeMap, err := dedupe(KindScope, batch.Scopes)
	if err != nil {
		return PreparedBatch{}, err
	}
	spans := make([]PreparedEvent, 0, len(batch.Spans))
	for _, s := range batch.Spans {
		if s.Resource >= len(resourceMap) || s.Scope >= len(scopeMap) {
			return PreparedBatch{}, errors.New("ledger: span references a missing resource or scope")
		}
		resource, scope := resources[resourceMap[s.Resource]], scopes[scopeMap[s.Scope]]
		e, err := prepareEvent(KindSpan, map[string]any{
			"resource_hash": resource.ContentHash, "scope_hash": scope.ContentHash, "span": s.Span,
		})
		if err != nil {
			return PreparedBatch{}, err
		}
		spans = append(spans, e)
	}
	size := 0
	for _, list := range [][]PreparedEvent{resources, scopes, spans} {
		for _, e := range list {
			size += len(e.Canonical)
			if size > MaxBatchCanonicalBytes {
				return PreparedBatch{}, ErrBatchTooLarge
			}
		}
	}
	return PreparedBatch{Resources: resources, Scopes: scopes, Spans: spans}, nil
}

// NewEvent is a row of evidence_event to insert.
type NewEvent struct {
	Context
	Seq         int64
	Kind        string
	ReceivedAt  time.Time
	EventTime   *time.Time
	TraceID     *string
	SpanID      *string
	ContentHash string
	Payload     any
	Hash        string
	PrevHash    *string
}

// Head is the head of a chain: the last seq and hash (nil for an empty chain).
type Head struct {
	Seq  int64
	Hash *string
}

// ChainRows are the rows that extend a chain whose head is head with events: each gets the next seq and the hash that
// links it to the previous one. It returns them with the new head.
func ChainRows(ctx Context, events []PreparedEvent, head Head, receivedAt time.Time) ([]NewEvent, Head) {
	seq, prev := head.Seq, head.Hash
	rows := make([]NewEvent, 0, len(events))
	received := wire.ISO(receivedAt)
	for _, e := range events {
		seq++
		prevText := ""
		if prev != nil {
			prevText = *prev
		}
		hash := ChainHash(prevText, EnvelopeCanonical(EnvelopeMeta{
			TenantID: ctx.TenantID, ProjectID: ctx.ProjectID, EnvironmentID: ctx.EnvironmentID,
			Seq: seq, Kind: e.Kind, ReceivedAt: received,
		}, e.Canonical))
		rows = append(rows, NewEvent{
			Context: ctx, Seq: seq, Kind: e.Kind, ReceivedAt: receivedAt, EventTime: e.EventTime,
			TraceID: e.TraceID, SpanID: e.SpanID, ContentHash: e.ContentHash, Payload: e.Payload,
			Hash: hash, PrevHash: prev,
		})
		h := hash
		prev = &h
	}
	return rows, Head{Seq: seq, Hash: prev}
}

// EndUserRow is a row of end_user_trace: a user named in a trace, with the first seq that names it.
type EndUserRow struct {
	Context
	UserRef  string
	TraceID  string
	FirstSeq int64
}

// EndUserRows are the lookup rows of the spans of a batch: one per (user id, trace), with the first seq of the batch
// that names the user in the trace. It reads only the end-user span attributes (string values). firstSeq is the seq of
// spans[0].
func EndUserRows(ctx Context, spans []PreparedEvent, firstSeq int64) []EndUserRow {
	keys := semconv.EndUserKeys()
	var rows []EndUserRow
	seen := map[string]struct{}{}
	for i, event := range spans {
		// Cheap test on the canonical text first: most spans name no user.
		if event.TraceID == nil || !slices.ContainsFunc(keys, func(k string) bool { return strings.Contains(event.Canonical, `"`+k+`"`) }) {
			continue
		}
		for _, ref := range endUsersOf(event.Payload, keys) {
			id := ref + "\x00" + *event.TraceID
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			rows = append(rows, EndUserRow{Context: ctx, UserRef: ref, TraceID: *event.TraceID, FirstSeq: firstSeq + int64(i)})
		}
	}
	return rows
}

// endUsersOf is the user ids a span payload names, in attribute order.
func endUsersOf(payload any, keys []string) []string {
	root, _ := payload.(map[string]any)
	span, _ := root["span"].(map[string]any)
	attributes, _ := span["attributes"].([]any)
	var out []string
	for _, a := range attributes {
		attribute, _ := a.(map[string]any)
		key, _ := attribute["key"].(string)
		if !slices.Contains(keys, key) {
			continue
		}
		value, _ := attribute["value"].(map[string]any)
		ref, ok := value["stringValue"].(string)
		if !ok || ref == "" || len(ref) > maxEndUserBytes {
			continue
		}
		out = append(out, ref)
	}
	return out
}
