//go:build integration

// Package analytics tests the read API of the analytics domain over OTLP data the tests send themselves or the read
// scenarios of the harness: environment health, conversations, turns, traces, pipelines, tool calls, who may read what,
// the errors of the input of every read and the isolation of the organizations. Written from the API spec
// (go/openapi.json).
package analytics

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// t0 is the instant, in ms, the turns of these tests count from (2027-01-15).
const t0 int64 = 1_800_000_000_000

const hourMs = int64(time.Hour / time.Millisecond)

// ctxflowScope is the instrumentation scope of the SDK.
var ctxflowScope = map[string]any{"name": "ctxflow-otel"}

// idPrefix is the two hex digits of n that start the trace and span ids of its turn.
func idPrefix(n int) string { return fmt.Sprintf("%02x", n) }

// nanosAt is the OTLP nanosecond text of the instant that is hour hours and ms ms after t0.
func nanosAt(hour int, ms int64) string {
	return strconv.FormatInt((t0+int64(hour)*hourMs+ms)*1_000_000, 10)
}

// turnSpan is a span of the turn n, labelled label (1 is the root), that starts at ms after the turn starts, hour hours
// after t0.
func turnSpan(n, hour, label, parent int, name string, from, to int64, attrs ...harness.KeyValue) harness.OTLPSpan {
	id := func(label int) string { return fmt.Sprintf("%s%014d", idPrefix(n), label) }
	span := harness.WireSpan(harness.WireSpanOptions{
		TraceID: idPrefix(n) + strings.Repeat("ab", 15), SpanID: id(label), Name: name,
		Start: nanosAt(hour, from), End: nanosAt(hour, to), Attributes: attrs,
	})
	if parent != 0 {
		span["parentSpanId"] = id(parent)
	}
	return span
}

// turnResource is the resource of the turn spans of the service.
func turnResource(service string, spans ...harness.OTLPSpan) map[string]any {
	return map[string]any{
		"resource":   map[string]any{"attributes": []harness.KeyValue{harness.Attribute("service.name", service)}},
		"scopeSpans": []any{map[string]any{"scope": ctxflowScope, "spans": spans}},
	}
}

// otlpRequest is one OTLP request of these resources.
func otlpRequest(resources ...map[string]any) map[string]any {
	list := make([]any, len(resources))
	for i, r := range resources {
		list[i] = r
	}
	return map[string]any{"resourceSpans": list}
}

// agentTurnResource is one agent turn that starts hour hours after t0.
func agentTurnResource(n, hour int) map[string]any {
	return turnResource("last-turn-agent", turnSpan(n, hour, 1, 0, "agent.turn", 0, 5000,
		harness.Attribute("user.id", "alice"), harness.Attribute("session.id", "conv-"+strconv.Itoa(n)),
		harness.Attribute("ctxflow.agent.operation", "invoke")))
}

// lastTurn is the part of the environment health that these tests read.
type lastTurn struct {
	LastTurnAt *string `json:"lastTurnAt"`
}

// assertLastTurn fails unless the health of the environment says that the newest turn started hour hours after t0.
func assertLastTurn(t *testing.T, s *harness.Server, owner harness.Credential, tenant harness.Tenant, hour int) {
	t.Helper()
	health := harness.GetJSON[lastTurn](t, s, owner, "/api/v1/environments/"+tenant.EnvironmentID+"/health?"+harness.Window)
	got := harness.Deref(t, health.LastTurnAt, "lastTurnAt")
	harness.AssertTimeText(t, "lastTurnAt", got, time.UnixMilli(t0+int64(hour)*hourMs))
}

func TestEnvironmentHealthLastTurn(t *testing.T) {
	s := harness.StartServer(t)
	t.Run("lastTurnAt is the start of the newest turn, whatever order the turns arrived in", func(t *testing.T) {
		tenant := harness.SeedTenant(t, "last-turn")
		owner := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
		// The newest turn (hour 5) arrives first, an older one (hour 0) last: the last received is not the newest.
		for _, turn := range []struct{ n, hour int }{{1, 5}, {2, 2}, {3, 0}} {
			harness.IngestOK(t, s, tenant.Secret, otlpRequest(agentTurnResource(turn.n, turn.hour)))
		}
		assertLastTurn(t, s, owner, tenant, 5)
	})
	t.Run("lastTurnAt stays the newest turn after a backfill of many older turns received later", func(t *testing.T) {
		tenant := harness.SeedTenant(t, "last-turn-backfill")
		owner := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
		harness.IngestOK(t, s, tenant.Secret, otlpRequest(agentTurnResource(1, 50)))
		// One request with 40 older turns, all received after the newest one.
		backfill := make([]map[string]any, 40)
		for i := range backfill {
			backfill[i] = agentTurnResource(i+2, i)
		}
		harness.IngestOK(t, s, tenant.Secret, otlpRequest(backfill...))
		assertLastTurn(t, s, owner, tenant, 50)
	})
}
