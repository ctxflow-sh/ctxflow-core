// Package demosample is the sample data of a ctxflow instance: a week of traces of a fictional support assistant, which
// the demo agent and `ctxflow setup --sample` load into an environment so that every view of it has data.
package demosample

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The fixture goes through the same path as a request to `/v1/traces`: decode and ingest, with the text and projection
// hooks, under the same hard cap. Only the ids (new for every load) and the times (moved to end just before now) differ
// from the fixture.

//go:embed demo.otlp.json.gz
var sampleFS embed.FS

const (
	fixture = "demo.otlp.json.gz"
	// batchSpans is the spans of one append: a hundred-odd traces, far under what the ingest route accepts.
	batchSpans = 400
	dayNs      = int64(24 * time.Hour)
	// marginNs is how long before the load the data ends, so no span is in the future.
	marginNs = int64(time.Minute)
	// maxFixtureBytes bounds the decompressed fixture.
	maxFixtureBytes = 256 << 20
)

// Ingester appends a decoded OTLP request to the chain; the ingest module implements it.
type Ingester interface {
	Ingest(ctx context.Context, c ledger.Context, request *ingest.TraceRequest, storeText bool, limits ingest.Limits) (ingest.LeftOut, error)
}

// HardCaps says the monthly span hard cap of an organization, for the error of a load that hits it.
type HardCaps interface {
	HardCap(ctx context.Context, tenantID string) (int64, bool)
}

// readFixture is the decoded fixture.
func readFixture() (*ingest.TraceRequest, error) {
	raw, err := sampleFS.ReadFile(fixture)
	if err != nil {
		return nil, fmt.Errorf("demo sample: %w", err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("demo sample: %w", err)
	}
	body, err := io.ReadAll(io.LimitReader(zr, maxFixtureBytes))
	if err != nil {
		return nil, fmt.Errorf("demo sample: %w", err)
	}
	limits := ingest.DefaultLimits()
	limits.MaxBodyBytes = maxFixtureBytes
	request, err := ingest.DecodeTraceRequest(body, ingest.FormatJSON, limits)
	if err != nil {
		return nil, fmt.Errorf("demo sample: %w", err)
	}
	return request, nil
}

// randomHex is random lowercase hex of n bytes.
func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("random id: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// lastEnd is the latest end time of the request, in ns.
func lastEnd(request *ingest.TraceRequest) (int64, error) {
	var last int64
	for _, rs := range request.ResourceSpans {
		for _, ss := range rs.ScopeSpans {
			for _, span := range ss.Spans {
				end, err := strconv.ParseInt(span.EndTimeUnixNano, 10, 64)
				if err != nil {
					return 0, fmt.Errorf("demo sample: span end: %w", err)
				}
				last = max(last, end)
			}
		}
	}
	return last, nil
}

// remapper gives new trace and span ids (the same new id wherever an old one appears, so the parent links hold) and
// moves times by shift nanoseconds.
type remapper struct {
	shift  int64
	traces map[string]string
	spans  map[string]string
}

func (m *remapper) trace(id string) (string, error) {
	if known, ok := m.traces[id]; ok {
		return known, nil
	}
	fresh, err := randomHex(16)
	m.traces[id] = fresh
	return fresh, err
}

func (m *remapper) span(trace, id string) (string, error) {
	if id == "" {
		return "", nil
	}
	key := trace + "/" + id
	if known, ok := m.spans[key]; ok {
		return known, nil
	}
	fresh, err := randomHex(8)
	m.spans[key] = fresh
	return fresh, err
}

func (m *remapper) moved(ns string) (string, error) {
	v, err := strconv.ParseInt(ns, 10, 64)
	if err != nil {
		return "", fmt.Errorf("demo sample: time %q: %w", ns, err)
	}
	return strconv.FormatInt(v+m.shift, 10), nil
}

// remapSpan returns the span with new ids and moved times.
func (m *remapper) remapSpan(span ingest.Span) (ingest.Span, error) {
	var err error
	oldTrace := span.TraceID
	if span.TraceID, err = m.trace(oldTrace); err != nil {
		return span, err
	}
	if span.SpanID, err = m.span(oldTrace, span.SpanID); err != nil {
		return span, err
	}
	if span.ParentSpanID, err = m.span(oldTrace, span.ParentSpanID); err != nil {
		return span, err
	}
	if span.StartTimeUnixNano, err = m.moved(span.StartTimeUnixNano); err != nil {
		return span, err
	}
	if span.EndTimeUnixNano, err = m.moved(span.EndTimeUnixNano); err != nil {
		return span, err
	}
	events := make([]ingest.Event, len(span.Events))
	for i, e := range span.Events {
		if e.TimeUnixNano, err = m.moved(e.TimeUnixNano); err != nil {
			return span, err
		}
		events[i] = e
	}
	span.Events = events
	span.Attributes, err = m.movedAttributes(span.Attributes)
	return span, err
}

// movedAttributes is the attributes with the times they carry moved like the span times.
func (m *remapper) movedAttributes(attributes []ingest.KeyValue) ([]ingest.KeyValue, error) {
	out := slices.Clone(attributes)
	for i, kv := range out {
		if kv.Key != semconv.SourceModifiedAt || kv.Value == nil || kv.Value.String == nil {
			continue
		}
		at, err := time.Parse(time.RFC3339, *kv.Value.String)
		if err != nil {
			return nil, fmt.Errorf("demo sample: time %q: %w", *kv.Value.String, err)
		}
		moved := at.Add(time.Duration(m.shift)).UTC().Format(time.RFC3339)
		value := *kv.Value
		value.String = &moved
		out[i].Value = &value
	}
	return out, nil
}

// remapSample is the fixture with new ids and its times moved by a whole number of days, so that the last span ends
// before now and the days of the fixture stay UTC days. Each batch is a request of at most batchSpans spans, with the
// resource and scope it needs.
func remapSample(request *ingest.TraceRequest, now time.Time) ([]*ingest.TraceRequest, error) {
	end, err := lastEnd(request)
	if err != nil {
		return nil, err
	}
	m := &remapper{shift: (now.UnixNano() - marginNs - end) / dayNs * dayNs, traces: map[string]string{}, spans: map[string]string{}}
	var batches []*ingest.TraceRequest
	for _, rs := range request.ResourceSpans {
		for _, ss := range rs.ScopeSpans {
			spans := make([]ingest.Span, len(ss.Spans))
			for i, span := range ss.Spans {
				if spans[i], err = m.remapSpan(span); err != nil {
					return nil, err
				}
			}
			for at := 0; at < len(spans); at += batchSpans {
				scope := ss
				scope.Spans = spans[at:min(at+batchSpans, len(spans))]
				resource := rs
				resource.ScopeSpans = []ingest.ScopeSpans{scope}
				batches = append(batches, &ingest.TraceRequest{ResourceSpans: []ingest.ResourceSpans{resource}})
			}
		}
	}
	return batches, nil
}

// Load loads the sample data into the environment of chain: the spans of the last week, ending just before now. It
// returns how many spans it appended. It appends in several batches and refuses, before a batch, when the organization
// is at its hard cap of spans.
func Load(ctx context.Context, ingester Ingester, caps HardCaps, chain ledger.Context, now time.Time) (int, error) {
	fixture, err := readFixture()
	if err != nil {
		return 0, err
	}
	batches, err := remapSample(fixture, now)
	if err != nil {
		return 0, err
	}
	spans := 0
	for _, request := range batches {
		_, err := ingester.Ingest(ctx, chain, request, true, ingest.DefaultLimits())
		if errors.Is(err, ingest.ErrHardCap) {
			limit, _ := caps.HardCap(ctx, chain.TenantID)
			return spans, apierr.NewLimitExceeded("spans.per_month", float64(limit))
		}
		if err != nil {
			return spans, err
		}
		spans += len(request.ResourceSpans[0].ScopeSpans[0].Spans)
	}
	return spans, nil
}
