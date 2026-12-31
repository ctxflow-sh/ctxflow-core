//go:build integration

package projection

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// ingestSpans are the ingestion spans that make the index writes and source reads signals: a chunk written and deleted,
// and a document read.
func ingestSpans() []harness.PipelineSpan {
	return []harness.PipelineSpan{
		{Name: "ingest.upsert", Service: "pipeline", Trace: 1, Span: 1, At: harness.ScenarioDay + "T08:00:00.123Z", IDs: []string{"chunk-1"}, SourceID: "doc-1", SourceVersion: "v1"},
		{Name: "ingest.delete", Service: "pipeline", Trace: 2, Span: 2, At: harness.ScenarioDay + "T08:05:00.000Z", IDs: []string{"chunk-1"}},
		{Name: "ingest.parse", Service: "corpus", Trace: 3, Span: 3, At: harness.ScenarioDay + "T08:10:00.000Z", SourceID: "doc-1", SourceVersion: "v2"},
	}
}

func TestIngestionEvents(t *testing.T) {
	e := ingestEventsSuite{harness.StartServer(t)}
	t.Run("ingestion events: ingest.upsert, ingest.delete and ingest.parse (POST /v1/traces)", func(t *testing.T) {
		t.Run("shows index writes and source reads with first and last seen, once per span, and isolates tenants", e.shows)
	})
}

// stepRow is a span with a step of the database and the chunks it names.
type stepRow struct {
	StepKind string   `db:"step_kind"`
	SourceID *string  `db:"source_id"`
	Chunks   []string `db:"chunks"`
}

// signalRow is a signal of the capabilities of an environment.
type signalRow struct {
	Signal    string  `json:"signal"`
	Present   bool    `json:"present"`
	FirstSeen *string `json:"firstSeen"`
	LastSeen  *string `json:"lastSeen"`
}

// signalSeen is whether the signal is present in the capabilities of the environment, and its first and last time.
type signalSeen struct {
	Present         bool
	FirstSeen, Last *string
}

func seenOf(t *testing.T, s *harness.Server, cred harness.Credential, environmentID, id string) signalSeen {
	t.Helper()
	capabilities := harness.OK[struct {
		Signals []signalRow `json:"signals"`
	}](t, harness.Get(t, s, cred, "/api/v1/environments/"+environmentID+"/capabilities"))
	signal := harness.Find(t, capabilities.Signals, "signal "+id, func(s signalRow) bool { return s.Signal == id })
	return signalSeen{signal.Present, signal.FirstSeen, signal.LastSeen}
}

// ingestEventsSuite is the server of the ingestion events tests.
type ingestEventsSuite struct{ s *harness.Server }

func (e ingestEventsSuite) shows(t *testing.T) {
	s := e.s
	a := harness.SeedTenant(t, "ingest-events")
	b := harness.SeedEnvironment(t, a, "ingest-events-other")
	cred := harness.OwnerCredential(t, a)
	harness.IngestOK(t, s, a.Secret, harness.PipelineBody(ingestSpans()...))

	steps := harness.Rows[stepRow](t, `
		select s.step_kind, s.step_source_id as source_id,
		  coalesce(array_agg(c.chunk_id) filter (where c.chunk_id is not null), '{}') as chunks
		from span s left join span_chunk c on c.span_id = s.id
		where s.environment_id = $1 and s.step_kind is not null
		group by s.id order by s.seq`, a.EnvironmentID)
	harness.Equal(t, "step spans", steps, []stepRow{
		{"upsert", new("doc-1"), []string{"chunk-1"}},
		{"delete", nil, []string{"chunk-1"}},
		{"parse", new("doc-1"), []string{}},
	})

	// Index writes and source reads are present in the capabilities, with first and last seen (the spans start one
	// second before they end).
	writes := signalSeen{true, new(harness.ScenarioDay + "T07:59:59.123Z"), new(harness.ScenarioDay + "T08:04:59.000Z")}
	harness.Equal(t, "index-writes", seenOf(t, s, cred, a.EnvironmentID, "index-writes"), writes)
	harness.Equal(t, "source-reads", seenOf(t, s, cred, a.EnvironmentID, "source-reads"),
		signalSeen{true, new(harness.ScenarioDay + "T08:09:59.000Z"), new(harness.ScenarioDay + "T08:09:59.000Z")})

	// A pipeline re-sends a span by design: the same span ids add no event, the times do not move.
	harness.IngestOK(t, s, a.Secret, harness.PipelineBody(ingestSpans()...))
	harness.Equal(t, "index-writes after the re-send", seenOf(t, s, cred, a.EnvironmentID, "index-writes"), writes)
	distinct := func(environmentID string) int {
		return harness.One[int](t, `select count(distinct (trace_id, span_id))::int from span where environment_id = $1 and step_kind is not null`, environmentID)
	}
	harness.Equal(t, "step spans of A", distinct(a.EnvironmentID), 3)

	// The same spans in another environment of the project are events of that environment, and the first one is not
	// signalled by them.
	harness.Equal(t, "index-writes of B before", seenOf(t, s, cred, b.EnvironmentID, "index-writes"), signalSeen{})
	harness.IngestOK(t, s, b.Secret, harness.PipelineBody(ingestSpans()...))
	harness.Equal(t, "step spans of B", distinct(b.EnvironmentID), 3)
	harness.Equal(t, "source-reads of B", seenOf(t, s, cred, b.EnvironmentID, "source-reads").Present, true)

	// Another tenant sees none of it (RLS, as the app role): not its own context's rows only, and nothing without a
	// context.
	other := harness.SeedTenant(t, "ingest-events-foreign")
	visible := func(tenantID, projectID string) [2]int {
		var out [2]int
		err := harness.AppTx(t, tenantID, projectID, func(ctx context.Context, tx pgx.Tx) error {
			if err := tx.QueryRow(ctx, `select count(distinct (environment_id, trace_id, span_id))::int from span where step_kind is not null`).Scan(&out[0]); err != nil {
				return err
			}
			return tx.QueryRow(ctx, `select count(distinct (c.environment_id, s.trace_id, s.span_id, c.chunk_id))::int
				from span_chunk c join span s on s.id = c.span_id`).Scan(&out[1])
		})
		if err != nil {
			t.Fatalf("read as the app role: %v", err)
		}
		return out
	}
	harness.Equal(t, "rows of another tenant", visible(other.TenantID, other.ProjectID), [2]int{0, 0})
	harness.Equal(t, "rows of this tenant in another project", visible(a.TenantID, other.ProjectID), [2]int{0, 0})
	harness.Equal(t, "rows without a context", visible("", ""), [2]int{0, 0})
	harness.Equal(t, "rows of this tenant", visible(a.TenantID, a.ProjectID), [2]int{6, 4})
}
