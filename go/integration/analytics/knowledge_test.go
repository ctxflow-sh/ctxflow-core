//go:build integration

package analytics

import (
	"strconv"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// sourceState is the state of an item as its turn shows it: its ref, the state of its source and the reason.
type sourceState struct {
	Ref, State, Reason string
}

// turnKnowledge is what a turn says of the freshness of what it read: its omission kinds and the lineage of each item.
type turnKnowledge struct {
	Omissions []struct {
		Kind string `json:"kind"`
	} `json:"omissions"`
	ToolCalls []struct {
		ContextItems []struct {
			Ref     string `json:"ref"`
			Lineage struct {
				SourceState      string `json:"sourceState"`
				SourceReasonCode string `json:"sourceReasonCode"`
			} `json:"lineage"`
		} `json:"contextItems"`
	} `json:"toolCalls"`
}

// knowledgeSuite is an environment with the ingestions, deletions and reads of the knowledge scenario.
type knowledgeSuite struct {
	s      *harness.Server
	tenant harness.Tenant
	cred   harness.Credential
	// nextSpan labels the spans of the ingestions.
	nextSpan int
}

// ingestOf is a parse, chunk and upsert of one source version, in one trace.
func (k *knowledgeSuite) ingestOf(trace int, source, version, hash string, ids, hashes []string, at [3]string) []harness.PipelineSpan {
	named := harness.PipelineSpan{Service: "kb", Trace: trace, SourceID: source, SourceVersion: version, SourceHash: hash}
	spans := make([]harness.PipelineSpan, 3)
	for i, step := range []struct {
		name string
		ids  []string
	}{{"ingest.parse", nil}, {"ingest.chunk", ids}, {"ingest.upsert", ids}} {
		span := named
		span.Name, span.Span, span.At, span.IDs = step.name, k.nextSpan, at[i], step.ids
		if step.ids != nil {
			span.Hashes = hashes
		}
		spans[i] = span
		k.nextSpan++
	}
	return spans
}

// post sends the pipeline spans as one request.
func (k *knowledgeSuite) post(t *testing.T, spans ...harness.PipelineSpan) {
	t.Helper()
	harness.IngestOK(t, k.s, k.tenant.Secret, harness.PipelineBody(spans...))
}

// readRecord sends the turn n, in the conversation s-n, that reads the record crm/c1 at version v.
func (k *knowledgeSuite) readRecord(t *testing.T, n int, at, v string) {
	t.Helper()
	trace, label := 20+n, strconv.Itoa(n)
	harness.IngestOK(t, k.s, k.tenant.Secret, harness.RequestBody("crm-agent",
		harness.AgentSpan("crm", harness.SpanOptions{
			Trace: trace, Span: 1, At: at, Attributes: []harness.KeyValue{harness.Attribute("gen_ai.conversation.id", "s-"+label)},
		}),
		harness.ToolSpan("lookup", harness.SpanOptions{
			Trace: trace, Span: 2, Parent: 1, At: at, From: 100, To: 500,
			Attributes: []harness.KeyValue{
				harness.Attribute("ctxflow.data.source", "crm"),
				harness.StringList("ctxflow.data.record_ids", []string{"c1"}),
				harness.StringList("ctxflow.data.record_versions", []string{v}),
			},
		})))
}

// turn is the turn of the conversation s-label.
func (k *knowledgeSuite) turn(t *testing.T, label string) turnKnowledge {
	t.Helper()
	env := "/api/v1/environments/" + k.tenant.EnvironmentID
	conversations := harness.GetJSON[page[conversationRow]](t, k.s, k.cred, env+"/conversations?"+harness.Window+"&limit=100")
	conversation := harness.Find(t, conversations.Items, "conversation s-"+label, func(c conversationRow) bool { return c.Key == "s-"+label })
	turns := harness.GetJSON[page[struct {
		Ref string `json:"ref"`
	}]](t, k.s, k.cred, env+"/conversations/"+conversation.Ref+"/turns")
	first := harness.First(t, turns.Items, "turns of conversation s-"+label)
	return harness.GetJSON[turnKnowledge](t, k.s, k.cred, env+"/turns/"+first.Ref)
}

// state is the omission kinds of the turn of the conversation s-label and the lineage of each item it read.
func (k *knowledgeSuite) state(t *testing.T, label string) ([]string, []sourceState) {
	t.Helper()
	turn := k.turn(t, label)
	omissions := make([]string, 0, len(turn.Omissions))
	for _, o := range turn.Omissions {
		omissions = append(omissions, o.Kind)
	}
	items := []sourceState{}
	for _, call := range turn.ToolCalls {
		for _, item := range call.ContextItems {
			items = append(items, sourceState{item.Ref, item.Lineage.SourceState, item.Lineage.SourceReasonCode})
		}
	}
	return omissions, items
}

// assertState fails unless the turn of the conversation s-label has these omission kinds and item lineages.
func (k *knowledgeSuite) assertState(t *testing.T, label string, omissions []string, items ...sourceState) {
	t.Helper()
	gotOmissions, gotItems := k.state(t, label)
	harness.Equal(t, "omissions of s-"+label, gotOmissions, omissions)
	harness.Equal(t, "items of s-"+label, gotItems, items)
}

func TestDeletedChunksAndSources(t *testing.T) {
	k := &knowledgeSuite{s: harness.StartServer(t), nextSpan: 100}
	k.tenant = harness.SeedTenant(t, "rt-know")
	k.cred = harness.OwnerCredential(t, k.tenant)
	t.Run("flags a read of a deleted chunk, keeps a re-ingestion cleanup current, lists direct sources and compares a record read only with earlier writes", k.scenario)
}

// ingestKnowledge sends the sources of the scenario: documents with deleted, kept and re-ingested chunks, and a direct write.
func (k *knowledgeSuite) ingestKnowledge(t *testing.T) {
	t.Helper()
	h1, h2, h3, h9 := harness.HashText("1"), harness.HashText("2"), harness.HashText("3"), harness.HashText("9")
	times := [3]string{"08:00:00", "08:01:00", "08:02:00"}
	later := [3]string{"08:04:00", "08:05:00", "08:06:00"}
	// doc-a: the shape of the SDK delete: the source and its chunk ids, in a trace of its own.
	k.post(t, k.ingestOf(1, "doc-a", "v1", harness.HashText("a"), []string{"c-1", "c-2"}, []string{h1, h2}, times)...)
	k.post(t, harness.PipelineSpan{
		Name: "ingest.delete", Service: "kb", Trace: 4, Span: 8, At: "08:30:00", SourceID: "doc-a", SourceVersion: "v3", IDs: []string{"c-1", "c-2"},
	})
	// doc-b: a live control.
	k.post(t, k.ingestOf(2, "doc-b", "v1", harness.HashText("b"), []string{"c-3"}, []string{h3}, times)...)
	// doc-c: re-ingested without deleting the v1 chunks (3 live chunks, 1 of the current version).
	k.post(t, k.ingestOf(8, "doc-c", "v1", harness.HashText("d"), []string{"c-5", "c-6"}, []string{h1, h2}, times)...)
	k.post(t, k.ingestOf(9, "doc-c", "v2", harness.HashText("e"), []string{"c-7"}, []string{h3}, later)...)
	// doc-e: a re-ingestion cleanup: the delete of the v1 chunks is in the trace of the v2 parse.
	k.post(t, k.ingestOf(10, "doc-e", "v1", harness.HashText("f"), []string{"c-10", "c-11"}, []string{h1, h2}, times)...)
	k.post(t, append(k.ingestOf(11, "doc-e", "v2", harness.HashText("1"), []string{"c-12"}, []string{h3}, later), harness.PipelineSpan{
		Name: "ingest.delete", Service: "kb", Trace: 11, Span: 90, At: "08:07:00", SourceID: "doc-e", SourceVersion: "v2", IDs: []string{"c-10", "c-11"},
	})...)
	// doc-f: a chunk deleted and written again under the same id.
	k.post(t, k.ingestOf(12, "doc-f", "v1", harness.HashText("2"), []string{"c-20"}, []string{h1}, times)...)
	k.post(t, harness.PipelineSpan{Name: "ingest.delete", Service: "kb", Trace: 13, Span: 91, At: "08:10:00", SourceID: "doc-f", IDs: []string{"c-20"}})
	k.post(t, harness.PipelineSpan{
		Name: "ingest.upsert", Service: "kb", Trace: 14, Span: 92, At: "08:20:00", SourceID: "doc-f", SourceVersion: "v1",
		SourceHash: harness.HashText("2"), IDs: []string{"c-20"}, Hashes: []string{h1},
	})
	// A direct write: no chunk step.
	k.post(t, harness.PipelineSpan{
		Name: "ingest.upsert", Service: "faq-loader", Trace: 3, Span: 7, At: "08:03:00", SourceID: "faq/manual.md", SourceVersion: "m1",
		SourceHash: harness.HashText("c"), IDs: []string{"c-9"}, Hashes: []string{h9},
	})
	for _, read := range []struct {
		label, at, id, hash string
	}{{"1", "09:00:00", "c-1", h1}, {"2", "09:01:00", "c-3", h3}, {"3", "08:20:00", "c-2", h2}, {"4", "09:02:00", "c-12", h3}, {"5", "09:03:00", "c-20", h1}} {
		harness.IngestOK(t, k.s, k.tenant.Secret, harness.ChunkReadBody(read.label, read.at, []string{read.id}, []string{read.hash}))
	}
}

func (k *knowledgeSuite) scenario(t *testing.T) {
	k.ingestKnowledge(t)
	// Records: v1 written, read, then v2 written.
	record := func(trace, span int, at, version string) harness.PipelineSpan {
		return harness.PipelineSpan{
			Name: "data.write", Service: "crm-sync", Trace: trace, Span: span, At: at,
			Record: &harness.PipelineRecord{Source: "crm", IDs: []string{"c1"}, Versions: []string{version}},
		}
	}
	k.post(t, record(5, 9, "08:10:00", "1"))
	k.readRecord(t, 6, "08:20:00", "1")
	k.post(t, record(6, 10, "08:40:00", "2"))
	k.readRecord(t, 7, "08:50:00", "1")

	// Sources: a deleted chunk list leaves its document as a document (0 live chunks); the cleanup and the direct write
	// are documents with their live chunks.
	type figure struct {
		Value *bool `json:"value"`
	}
	type sourceRow struct {
		SourceID   string `json:"sourceId"`
		Op         string `json:"op"`
		LiveChunks struct {
			Value *int `json:"value"`
		} `json:"liveChunks"`
		IndexUpToDate       figure `json:"indexUpToDate"`
		DeletedStillIndexed figure `json:"deletedStillIndexed"`
	}
	sources := harness.GetJSON[struct {
		Items []sourceRow `json:"items"`
	}](t, k.s, k.cred, "/api/v1/environments/"+k.tenant.EnvironmentID+"/data/sources?from=2027-01-01T00:00:00Z&to=2027-02-01T00:00:00Z")
	type sourceFigures struct {
		Op                  string
		Live                int
		UpToDate, DeletedIn bool
	}
	rows := map[string]sourceFigures{}
	for _, i := range sources.Items {
		rows[i.SourceID] = sourceFigures{
			i.Op, harness.Deref(t, i.LiveChunks.Value, "liveChunks of "+i.SourceID),
			harness.Deref(t, i.IndexUpToDate.Value, "indexUpToDate of "+i.SourceID), harness.Deref(t, i.DeletedStillIndexed.Value, "deletedStillIndexed of "+i.SourceID),
		}
	}
	harness.Equal(t, "sources", rows, map[string]sourceFigures{
		"doc-a": {"update", 0, false, false}, "doc-b": {"update", 1, true, false}, "doc-c": {"update", 1, true, false},
		"doc-e": {"update", 1, true, false}, "doc-f": {"update", 1, true, false}, "faq/manual.md": {"update", 1, true, false},
	})

	// Read after the chunk delete: stale. Before it: not stale.
	k.assertState(t, "1", []string{"stale_context"}, sourceState{"c-1", "stale", "chunk_deleted"})
	k.assertState(t, "3", []string{}, sourceState{"c-2", "current", "hash_match"})
	k.assertState(t, "2", []string{}, sourceState{"c-3", "current", "hash_match"})
	// Cleanup delete: v2 stays current. Deleted then written again: current.
	k.assertState(t, "4", []string{}, sourceState{"c-12", "current", "hash_match"})
	k.assertState(t, "5", []string{}, sourceState{"c-20", "current", "hash_match"})
	// Records: a read is compared only with the writes that were already there.
	k.assertState(t, "6", []string{}, sourceState{"crm/c1", "current", "version_match"})
	k.assertState(t, "7", []string{"stale_context"}, sourceState{"crm/c1", "stale", "version_mismatch"})
}
