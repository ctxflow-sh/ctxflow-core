//go:build integration

package db

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// spanTables are the span read tables: one row per span version, and the child rows of each (RLS-forced).
var spanTables = []string{"span", "span_text", "span_document", "span_chunk", "span_artifact_ref", "span_artifact_pair", "span_event", "span_link"}

// maybeEmpty are the tables that the ingested fixture and the seed may leave without rows: a table with no rows cannot
// leak, and the others must not be empty.
var maybeEmpty = map[string]bool{"span_text": true, "span_artifact_pair": true, "span_event": true, "span_link": true}

// rowsOf counts the rows of table that belong to the tenant, as the superuser (no RLS).
func rowsOf(t *testing.T, table string, tenant harness.Tenant) int {
	t.Helper()
	return harness.One[int](t, `select count(*)::int from `+pgx.Identifier{table}.Sanitize()+` where tenant_id = $1`, tenant.TenantID)
}

// view is what the app role reads from a table: its distinct tenant ids and its row count.
type view struct {
	Tenants []string
	Rows    int
}

// readView reads table as the app role with the context of tenant and the project of project.
func readView(t *testing.T, table string, tenant, project harness.Tenant) view {
	t.Helper()
	var v view
	err := harness.AppTx(t, tenant.TenantID, project.ProjectID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select coalesce(array_agg(distinct tenant_id), '{}'), count(*)::int from `+pgx.Identifier{table}.Sanitize()).
			Scan(&v.Tenants, &v.Rows)
	})
	if err != nil {
		t.Fatalf("read %s: %v", table, err)
	}
	return v
}

// seedSpanRows posts rows for every span table into one tenant: a plain span with an input text, an event and a link
// (span_text, span_event, span_link), and a step whose output declares the input it comes from (span_artifact_ref,
// span_artifact_pair).
func seedSpanRows(t *testing.T, s *harness.Server, tenant harness.Tenant) {
	t.Helper()
	const at = "2023-11-14T22:13:20Z"
	plain := harness.NewSpan(harness.SpanOptions{Name: "rls-rows", Trace: 1, Span: 1, At: at, Attributes: []harness.KeyValue{harness.Attribute("input.value", "rls text")}})
	plain["traceId"], plain["spanId"] = "0af7651916cd43dd8448eb211c80319c", "b7ad6b7169203331"
	plain["events"] = []any{map[string]any{"name": "rls.event", "timeUnixNano": harness.Nano(at, 500)}}
	plain["links"] = []any{map[string]any{"traceId": "1af7651916cd43dd8448eb211c80319c", "spanId": "c7ad6b7169203331"}}
	step := harness.StepSpan(harness.StepOptions{
		Name: "derive", Trace: 78, Span: 78,
		Inputs:  []harness.StepArtifact{{Kind: "doc", ID: "rls-d1", Hash: strings.Repeat("aa", 32)}},
		Outputs: []harness.StepArtifact{{Kind: "chunk", ID: "rls-c1", Hash: strings.Repeat("bb", 32)}},
		Derived: [][]int{{0}},
	})
	for _, body := range []map[string]any{harness.RequestBody("it", plain), harness.RequestBody("svc", step)} {
		if r := harness.PostTraces(t, s, tenant.Secret, body); r.Status != http.StatusOK {
			t.Fatalf("ingest -> %d: %s", r.Status, r.Body)
		}
	}
}

// TestRLSSpanTables ingests the agent-traces fixture and the seed rows into two tenants (a real ingest) and checks the
// span read tables.
func TestRLSSpanTables(t *testing.T) {
	s := harness.StartServer(t)
	va := harness.IngestFixture(t, s, "ctxobs", harness.IngestOptions{})
	vb := harness.IngestFixture(t, s, "ctxobs", harness.IngestOptions{})
	for _, tenant := range []harness.Tenant{va, vb} {
		seedSpanRows(t, s, tenant)
	}
	t.Run("RLS of the span read tables (real ingest of the agent-traces fixture with its ingest spans, in both tenants)", func(t *testing.T) {
		for _, table := range spanTables {
			t.Run(table+" has rows in both tenants and the app role reads only its own", func(t *testing.T) {
				ownA, ownB := rowsOf(t, table, va), rowsOf(t, table, vb)
				if !maybeEmpty[table] && (ownA == 0 || ownB == 0) {
					t.Errorf("%s has %d rows in A and %d in B, want some in both", table, ownA, ownB)
				}
				harness.Equal(t, "as A", readView(t, table, va, va), view{Tenants: []string{va.TenantID}, Rows: ownA})
				harness.Equal(t, "as B", readView(t, table, vb, vb), view{Tenants: []string{vb.TenantID}, Rows: ownB})
				// Tenant A with the project of tenant B: nothing of either tenant.
				harness.Equal(t, "A with the project of B", readView(t, table, va, vb), view{Tenants: []string{}})
			})
		}
		t.Run("two environments of one tenant with the same pipeline, trace and span ids never read each other (API)", func(t *testing.T) {
			twoEnvironments(t, s)
		})
	})
}
