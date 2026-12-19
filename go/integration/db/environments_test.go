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

// upsertBody is an ingest.upsert span of the indexer that stored one chunk, "shared-chunk", with the text hash.
func upsertBody(hash string) map[string]any {
	return harness.RequestBody("indexer", harness.NewSpan(harness.SpanOptions{
		Name: "ingest.upsert", Trace: 1, Span: 1, At: "07:59:59",
		Attributes: []harness.KeyValue{
			harness.Attribute("ctxflow.ingest.operation", "upsert"),
			harness.StringList("ctxflow.chunks.ids", []string{"shared-chunk"}),
			harness.StringList("ctxflow.chunks.text_hashes", []string{hash}),
		},
	}))
}

// runStep is a step of the pipeline run "same-run" that makes one chunk.
func runStep(name string, trace int, out string) harness.OTLPSpan {
	return harness.StepSpan(harness.StepOptions{
		Name: name, Trace: trace, Span: trace, Pipeline: &harness.Pipeline{ID: "same-run"},
		Outputs: []harness.StepArtifact{{Kind: "chunk", ID: out, Hash: strings.Repeat("dd", 32)}},
	})
}

func ingest(t *testing.T, s *harness.Server, tenant harness.Tenant, body map[string]any) {
	t.Helper()
	if r := harness.PostTraces(t, s, tenant.Secret, body); r.Status != http.StatusOK {
		t.Fatalf("ingest -> %d: %s", r.Status, r.Body)
	}
}

func twoEnvironments(t *testing.T, s *harness.Server) {
	tenant := harness.SeedTenant(t, "rls-two-env")
	other := harness.SeedEnvironment(t, tenant, "rls-two-env-b")
	ingest(t, s, tenant, upsertBody(strings.Repeat("aa", 32)))
	ingest(t, s, other, upsertBody(strings.Repeat("bb", 32)))
	ingest(t, s, other, upsertBody(strings.Repeat("cc", 32)))

	// RLS is tenant and project: the app role of the tenant sees both environments, so the environment filter is the
	// only thing that keeps them apart.
	type artifact struct{ Environment, Hash string }
	var got []artifact
	err := harness.AppTx(t, tenant.TenantID, tenant.ProjectID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select s.environment_id, r.version_hash from span_artifact_ref r join span s on s.id = r.span_id
			where r.artifact_ref = 'shared-chunk' and r.direction = 'output' order by 2`)
		if err != nil {
			return err
		}
		got, err = pgx.CollectRows(rows, pgx.RowToStructByPos[artifact])
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	harness.Equal(t, "artifact refs", got, []artifact{
		{tenant.EnvironmentID, strings.Repeat("aa", 32)}, {other.EnvironmentID, strings.Repeat("bb", 32)}, {other.EnvironmentID, strings.Repeat("cc", 32)},
	})

	// The API of each environment reads only its own spans, runs and provenance.
	for _, e := range []harness.Tenant{tenant, other} {
		page := harness.GetJSON[struct{ Items []any }](t, s, harness.Credential{Cookie: harness.SeedSession(t, e)}, "/api/v1/environments/"+e.EnvironmentID+"/spans?limit=100")
		harness.Equal(t, "spans of "+e.EnvironmentID, len(page.Items), 1)
	}

	// The same run id in both environments, with different steps and outputs.
	ingest(t, s, tenant, harness.RequestBody("svc", runStep("make", 41, "only-in-a")))
	ingest(t, s, other, harness.RequestBody("svc", runStep("make", 41, "only-in-b"), runStep("pack", 42, "also-in-b")))
	for _, c := range []struct {
		env          harness.Tenant
		steps        int
		mine, theirs string
	}{{tenant, 1, "only-in-a", "only-in-b"}, {other, 2, "only-in-b", "only-in-a"}} {
		cred := harness.Credential{Cookie: harness.SeedSession(t, c.env)}
		base := "/api/v1/environments/" + c.env.EnvironmentID
		runs := harness.GetJSON[struct {
			Items []struct {
				Ref       string
				StepCount int
			}
		}](t, s, cred, base+"/pipelines?"+harness.Window+"&limit=50")
		if len(runs.Items) != 1 || runs.Items[0].Ref != "same-run" || runs.Items[0].StepCount != c.steps {
			t.Errorf("runs of %s: %+v, want [same-run with %d steps]", c.env.EnvironmentID, runs.Items, c.steps)
		}
		graph := string(harness.Get(t, s, cred, base+"/provenance?start=run&run=same-run").Body)
		if !strings.Contains(graph, c.mine) || strings.Contains(graph, c.theirs) {
			t.Errorf("provenance of %s: has %s: %v, has %s: %v", c.env.EnvironmentID, c.mine, strings.Contains(graph, c.mine), c.theirs, strings.Contains(graph, c.theirs))
		}
	}
}
