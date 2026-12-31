package harness

import (
	"maps"
	"slices"
	"strconv"
	"testing"
	"time"
)

// SpanSpec is a short spec of one span of SpansBody.
type SpanSpec struct {
	ID     string
	Parent string
	Name   string
	Scope  string
	Kind   int
	// From and To are ms after SpecEpochMs.
	From, To int
	// Attrs are string or int attributes; they are written sorted by key.
	Attrs map[string]any
	// Status is the OTLP status code: 0 unset (default), 1 ok, 2 error.
	Status int
}

// SpecEpochMs is the instant From and To of a SpanSpec count from (08:00 of the scenario day), in ms since the epoch.
var SpecEpochMs = Date(0).Add(8 * time.Hour).UnixMilli()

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
			Start:      strconv.FormatInt((SpecEpochMs+int64(s.From))*1_000_000, 10),
			End:        strconv.FormatInt((SpecEpochMs+int64(s.To))*1_000_000, 10),
			Attributes: attrs, Status: map[string]any{"code": s.Status},
		}))
	}
	scopeSpans := make([]map[string]any, 0, len(scopes))
	for _, scope := range scopes {
		scopeSpans = append(scopeSpans, ScopeSpans(map[string]any{"name": scope}, bySpec[scope]))
	}
	return ExportOf(ResourceSpans(ServiceResource(service), scopeSpans...))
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
