package harness

import (
	"maps"
	"slices"
	"strconv"
	"testing"
)

// SpanSpec is a short spec of one span of SpansBody.
type SpanSpec struct {
	ID     string
	Parent string
	Name   string
	Scope  string
	Kind   int
	// From and To are ms after the instant 1_800_000_000_000 ms.
	From, To int
	// Attrs are string or int attributes; they are written sorted by key.
	Attrs map[string]any
	// Status is the OTLP status code: 0 unset (default), 1 ok, 2 error.
	Status int
}

// specEpochMs is the instant From and To of a SpanSpec count from.
const specEpochMs = 1_800_000_000_000

// SpansBody makes one OTLP request with every span of one trace under one service, grouped by instrumentation scope
// (in the order the scopes first appear).
func SpansBody(traceID string, spans []SpanSpec, service string) map[string]any {
	var scopes []string
	bySpec := map[string][]OTLPSpan{}
	for _, s := range spans {
		if _, seen := bySpec[s.Scope]; !seen {
			scopes = append(scopes, s.Scope)
		}
		var attrs []KeyValue
		for _, k := range slices.Sorted(maps.Keys(s.Attrs)) {
			attrs = append(attrs, Attribute(k, s.Attrs[k]))
		}
		bySpec[s.Scope] = append(bySpec[s.Scope], WireSpan(WireSpanOptions{
			TraceID: traceID, SpanID: s.ID, ParentSpanID: s.Parent, Name: s.Name, Kind: s.Kind,
			Start:      strconv.FormatInt((specEpochMs+int64(s.From))*1_000_000, 10),
			End:        strconv.FormatInt((specEpochMs+int64(s.To))*1_000_000, 10),
			Attributes: attrs, Status: map[string]any{"code": s.Status},
		}))
	}
	scopeSpans := make([]any, 0, len(scopes))
	for _, scope := range scopes {
		scopeSpans = append(scopeSpans, map[string]any{"scope": map[string]any{"name": scope}, "spans": bySpec[scope]})
	}
	return map[string]any{"resourceSpans": []any{map[string]any{
		"resource":   map[string]any{"attributes": []KeyValue{Attribute("service.name", service)}},
		"scopeSpans": scopeSpans,
	}}}
}

// IngestedTrace is an environment that holds one ingested trace, and a signed-in session on it.
type IngestedTrace struct {
	Tenant  Tenant
	Cookie  string
	TraceID string
}

// IngestTrace seeds a tenant, ingests one trace of service through the OTLP route (requiring 200) and signs in.
func IngestTrace(t testing.TB, s *Server, label, traceID string, spans []SpanSpec, service string) IngestedTrace {
	t.Helper()
	tenant, cookie := SeedOwnedTenant(t, label)
	IngestOK(t, s, tenant.Secret, SpansBody(traceID, spans, service))
	return IngestedTrace{Tenant: tenant, Cookie: cookie, TraceID: traceID}
}
