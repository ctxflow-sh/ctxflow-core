//go:build integration

// Package retention tests how long the server keeps what it ingests: the text of the spans (store-text switch, text
// retention, the text:sweep job) and the ledger (retention of the chain, its sweep, reads that hide what is past the
// floor). Written from the API spec (go/openapi.json).
package retention

import (
	"net/http"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// textSuite is what the text retention cases share: a server and the world of the settings cases.
type textSuite struct {
	s *harness.Server
}

func TestTextRetention(t *testing.T) {
	f := &textSuite{s: harness.StartServer(t)}
	t.Run("text retention: the text:sweep deletes expired text and leaves metrics and lineage intact", f.sweepKeepsMetrics)
	t.Run("text settings, store-text and the text sweep (T1, T2, T3, T4)", f.textSettings)
	t.Run("project settings: roles, other organization and invalid input (T1)", f.projectSettings)
}

// textValue is a text of a turn as the text read shows it (AnalyticsTextValue).
type textValue struct {
	State      string
	Text       *string
	Key        *string
	Bytes      *int
	ReceivedAt *string
}

// turnText is the text of a turn (AnalyticsTurnText).
type turnText struct {
	StoreText     bool
	RetentionDays int
	Prompt        textValue
	Answer        textValue
	ToolCalls     []struct {
		Items []struct{ Content textValue }
	}
}

// itemContents lists the content of every retrieved item of every tool call of the turn text.
func (tt turnText) itemContents() []textValue {
	var out []textValue
	for _, c := range tt.ToolCalls {
		for _, i := range c.Items {
			out = append(out, i.Content)
		}
	}
	return out
}

// textSettings is the text settings of a project (the body of PATCH settings and the fields of the project).
type textSettings struct {
	StoreText         bool
	TextRetentionDays int
}

// settingsPath is the settings route of a project.
func settingsPath(projectID string) string { return "/api/v1/projects/" + projectID + "/settings" }

// patchSettings sends a settings patch as cred.
func (f *textSuite) patchSettings(t *testing.T, cred harness.Credential, projectID string, body map[string]any) harness.Resp {
	t.Helper()
	return harness.API(t, f.s, cred, http.MethodPatch, settingsPath(projectID), body)
}

// assertDefinedCode asserts an error the operation declares in the spec: an envelope with defined true, the status and
// the code.
func assertDefinedCode(t *testing.T, r harness.Resp, status int, code string) harness.Envelope {
	t.Helper()
	e := harness.AssertCode(t, r, status, code)
	if !e.Defined {
		t.Errorf("the %s error of the operation is not declared in the spec: %s", code, r.Body)
	}
	return e
}

// ledgerSummary is the size and the head of the ledger of a tenant.
type ledgerSummary struct {
	N    int     `db:"n"`
	Head *string `db:"head"`
}

// textLedger reads the ledger summary of the tenant.
func textLedger(t *testing.T, tenantID string) ledgerSummary {
	t.Helper()
	return harness.One[ledgerSummary](t, `select count(*)::int as n, max(seq)::text as head from evidence_event where tenant_id = $1`, tenantID)
}

// textSweepResult is the answer of the text:sweep job.
type textSweepResult struct {
	Tenants, Projects, Expired, Failed int
}

// dbTextRow is a row of span_text.
type dbTextRow struct {
	Key        string     `db:"key"`
	Value      *string    `db:"value"`
	Bytes      int        `db:"bytes"`
	Seq        string     `db:"seq"`
	ExpiredAt  *time.Time `db:"expired_at"`
	ReceivedAt time.Time  `db:"received_at"`
}

// dbText reads the text rows of a trace, by key.
func dbText(t *testing.T, traceID string) []dbTextRow {
	t.Helper()
	return harness.Rows[dbTextRow](t, `select key, value, bytes, seq::text as seq, expired_at, received_at
		from span_text where trace_id = $1 order by key`, traceID)
}

// allValuesNull reports whether every row has lost its text.
func allValuesNull(rows []dbTextRow) bool {
	for _, r := range rows {
		if r.Value != nil {
			return false
		}
	}
	return true
}
