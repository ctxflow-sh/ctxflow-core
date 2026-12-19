//go:build integration

package analytics

import (
	"strconv"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// lineageSuite is the turn of a fixture that delivered an item of a source, and the lineage the API gives that item.
type lineageSuite struct {
	s       *harness.Server
	a       harness.Tenant
	cookie  harness.Credential
	turnRef string
	// item is the chunk of the turn, the source it declares and when it was retrieved (ms since the epoch).
	item struct {
		ref, sourceID string
		retrievedAt   int64
	}
}

// postDeleteEvents posts to the environment of tenant the pipeline events of a deleted source and of its deleted chunk,
// dated one millisecond before retrievedAt (after the ingest events of its source): an ingest.delete of the chunk and
// one of the source.
func (l *lineageSuite) postDeleteEvents(t *testing.T, tenant harness.Tenant) {
	t.Helper()
	deletedAt := strconv.FormatInt((l.item.retrievedAt-1)*1_000_000, 10)
	harness.IngestOK(t, l.s, tenant.Secret, harness.PipelineBody(
		harness.PipelineSpan{Name: "ingest.delete", Service: "corpus", Trace: 901, Span: 1, At: "08:00:00", SourceID: l.item.sourceID, Instant: deletedAt},
		harness.PipelineSpan{
			Name: "ingest.delete", Service: "idx", Trace: 902, Span: 2, At: "08:00:00", IDs: []string{l.item.ref}, SourceID: l.item.sourceID, Instant: deletedAt,
		}))
}

// lineage is the lineage of the item in the detail of its turn; the test fails when the turn does not hold the item.
func (l *lineageSuite) lineage(t *testing.T) map[string]any {
	t.Helper()
	detail := harness.GetJSON[harness.TurnDetail](t, l.s, l.cookie, "/api/v1/environments/"+l.a.EnvironmentID+"/turns/"+l.turnRef)
	var items []harness.ContextItem
	for _, c := range detail.ToolCalls {
		items = append(items, c.ContextItems...)
	}
	return harness.Find(t, items, "item "+l.item.ref+" in the turn detail", func(i harness.ContextItem) bool { return i.Ref == l.item.ref }).Lineage
}

func TestLineageTenantIsolation(t *testing.T) {
	l := &lineageSuite{s: harness.StartServer(t)}
	l.a = harness.IngestFixture(t, l.s, "ctxobs", harness.IngestOptions{})
	l.cookie = harness.Credential{Cookie: harness.SeedSession(t, l.a)}
	type chunkRead struct {
		TurnRef  string `db:"turn_ref"`
		ItemRef  string `db:"item_ref"`
		SourceID string `db:"source_id"`
		AtMs     int64  `db:"at_ms"`
	}
	row := harness.First(t, harness.Rows[chunkRead](t, `select t.trace_id || '-' || t.span_id as turn_ref, d.item_ref,
			d.declared ->> 'ctxflow.source_id' as source_id, floor(extract(epoch from c.started_at) * 1000)::bigint as at_ms
		from span_document d join span c on c.id = d.span_id
			join span t on t.trace_id = c.trace_id and t.environment_id = c.environment_id and t.turn_kind = 'agent'
		where c.environment_id = $1 and d.kind = 'chunk' and nullif(d.declared ->> 'ctxflow.source_id', '') is not null
		order by d.id limit 1`, l.a.EnvironmentID), "a chunk with a source id")
	l.turnRef, l.item.ref, l.item.sourceID, l.item.retrievedAt = row.TurnRef, row.ItemRef, row.SourceID, row.AtMs

	t.Run("ignores events of another environment of the same project and of another tenant", func(t *testing.T) {
		// The corpus items have ingest events of their own: the baseline is what they give before any foreign event is
		// posted, and it must not change.
		before := l.lineage(t)
		l.postDeleteEvents(t, harness.SeedEnvironment(t, l.a, "lineage-other"))
		l.postDeleteEvents(t, harness.SeedTenant(t, "lineage-foreign"))
		harness.Equal(t, "lineage", l.lineage(t), before)
	})
	t.Run("uses the events of its own environment (control: the same events, in A, are seen)", func(t *testing.T) {
		before := l.lineage(t)
		l.postDeleteEvents(t, l.a)
		after := l.lineage(t)
		// A deletion between the last ingest event and the retrieval makes the item stale.
		harness.Equal(t, "source state before", before["sourceState"], any("current"))
		harness.Equal(t, "source state after", after["sourceState"], any("stale"))
		harness.Equal(t, "source reason after", after["sourceReasonCode"], any("source_deleted"))
	})
}
