//go:build integration

package ingest

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// keysOf lists the keys of the left-out summary.
func keysOf(keys []ignoredKey) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = k.Key
	}
	return out
}

// leftOutRequest sends 2 + 5 attributes to leave out on the first span and 130 on the second.
func leftOutRequest() map[string]any {
	many := make([]harness.KeyValue, 130)
	for i := range many {
		many[i] = str("app.k"+strconv.Itoa(i), "v")
	}
	unknownTop := harness.KeyValue{"key": "ctxflow.unknown_top", "value": map[string]any{
		"kvlistValue": map[string]any{"values": []harness.KeyValue{str("ctxflow.llm.model", "m")}},
	}}
	first := harness.WireSpan(harness.WireSpanOptions{
		SpanID: "ffffffffffffff01", DroppedAttributes: new(2),
		Attributes: []harness.KeyValue{
			str("ctxflow.foo", "x"), str("ctxflow.foo", "y"), str("ctxflow_core.bar", "z"), unknownTop,
			str(strings.Repeat("k", 257), "long"), str("app.plain", "kept"),
		},
	})
	second := harness.WireSpan(harness.WireSpanOptions{SpanID: "ffffffffffffff02", Attributes: many})
	return harness.ExportRequest(harness.ExportOptions{
		Resource: []harness.KeyValue{str("service.name", "svc"), str("user.id", "someone")},
		Spans:    []harness.OTLPSpan{first, second},
	})
}

func (f *ingestSuite) leftOut(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "ignored")
	harness.AssertLeftOut(t, harness.PostTraces(t, f.s, tenant.Secret, leftOutRequest()), "4 attributes left out: unknown or reserved key; 1 attribute left out: a user id is not accepted on a resource; 1 attribute left out: key longer than 256 characters; 2 attributes left out: over the limit of 128 attributes per list")

	rows := harness.Events(t, tenant)
	requireKinds(t, rows, "resource", "scope", "span", "span")
	harness.AssertChain(t, rows, tenant)
	harness.AssertJSONMatches(t, "resource payload", payloadOf(t, rows[0]),
		`{"attributes":[{"key":"service.name","value":{"stringValue":"svc"}}],"droppedAttributesCount":1}`)
	first, second := spanOf(t, rows[2]), spanOf(t, rows[3])
	harness.Equal[any](t, "kept attributes", first["attributes"], harness.JSONValue(t, []byte(`[{"key":"app.plain","value":{"stringValue":"kept"}}]`)))
	// sent 2, plus ctxflow.foo (twice: duplicates of unknown keys do not reject), ctxflow_core.bar,
	// ctxflow.unknown_top (nested ctxflow.* under an unknown top-level key: left out whole, ADR-015) and the long key
	harness.Equal[any](t, "droppedAttributesCount of the first span", first["droppedAttributesCount"], float64(2+5))
	attrs, _ := second["attributes"].([]any)
	harness.Equal(t, "attributes kept of the second span", len(attrs), 128)
	harness.Equal[any](t, "droppedAttributesCount of the second span", second["droppedAttributesCount"], float64(2))
	assertAbsent(t, "the ledger", payloadsText(rows),
		"ctxflow.foo", "ctxflow_core.bar", "ctxflow.unknown_top", "ctxflow.llm.model", "someone", strings.Repeat("k", 257))

	// the tally is written in the background: poll the read
	summary := f.awaitIgnoredTotal(t, cookie, tenant, func(total int) bool { return total == 8 })
	harness.Equal(t, "byReason", summary.ByReason, map[string]int{"unknown_key": 5, "over_limit": 3, "unusable_evaluation": 0})
	for _, want := range []ignoredKey{{"ctxflow.foo", "unknown_key", 2}, {"ctxflow.unknown_top", "unknown_key", 1}} {
		if !slices.Contains(summary.TopKeys, want) {
			t.Errorf("topKeys %v lack %+v", summary.TopKeys, want)
		}
	}
	if len(summary.TopKeys) > 10 {
		t.Errorf("topKeys has %d entries, want at most 10", len(summary.TopKeys))
	}
	if summary.LastSeen == nil {
		t.Error("lastSeen is null")
	}
	assertIgnoredDays(t, tenant)
}

// assertIgnoredDays checks that the tally of the environment has one day, today (UTC).
func assertIgnoredDays(t *testing.T, tenant harness.Tenant) {
	t.Helper()
	var ignored struct{ Days map[string]any }
	harness.DecodeJSON(t, harness.One[string](t, `select ignored_attributes::text from environment where id = $1`, tenant.EnvironmentID), &ignored)
	days := make([]string, 0, len(ignored.Days))
	for day := range ignored.Days {
		days = append(days, day)
	}
	harness.Equal(t, "days of the tally", days, []string{time.Now().UTC().Format("2006-01-02")})
}

func (f *ingestSuite) leftOutRefused(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "ignored-refused")
	before := harness.SnapshotTenant(t, tenant.TenantID)
	refused := harness.PostTraces(t, f.s, tenant.Secret, ingRequest("not-a-span-id", str("ctxflow.refused", "x")))
	harness.Equal(t, "status", refused.Status, http.StatusBadRequest)
	harness.AssertUnchanged(t, tenant.TenantID, before)

	harness.AssertLeftOut(t, harness.PostTraces(t, f.s, tenant.Secret, ingRequest("ffffffffffffff03", str("ctxflow.counted", "x"))), "1 attribute left out: unknown or reserved key")
	summary := f.awaitIgnoredTotal(t, cookie, tenant, func(total int) bool { return total == 1 })
	// the counted key is there, the refused request's key is not
	harness.Equal(t, "byReason", summary.ByReason, map[string]int{"unknown_key": 1, "over_limit": 0, "unusable_evaluation": 0})
	harness.Equal(t, "topKeys", keysOf(summary.TopKeys), []string{"ctxflow.counted"})
}
