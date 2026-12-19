//go:build integration

package analytics

import (
	"fmt"
	"net/url"
	"slices"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// checkDetail checks the detail of the pdf run: steps in order, the retried attempt superseded, counts by kind, the
// dropped input, the child.
func (f *runsFixture) checkDetail(t *testing.T, pdf harness.PipelineRun) {
	detail := harness.RunDetailOf(t, f.s, f.cred, f.tenant, pdf.Ref)
	var children, steps []string
	for _, c := range detail.Children {
		children = append(children, harness.TextOr(c.Name, "-"))
	}
	for _, st := range detail.Steps {
		steps = append(steps, fmt.Sprintf("%s/%s/%s/%t", st.Name, attemptText(st.Attempt), st.Status, st.Superseded))
	}
	harness.Equal(t, "children", children, []string{"page"})
	harness.Equal(t, "steps", steps, []string{"ocr/1/failed/true", "ocr/2/ok/false", "split/-/ok/false", "embed/-/ok/false", "dedup/-/ok/false"})
	split := harness.Find(t, detail.Steps, "step split", func(s harness.RunStep) bool { return s.Name == "split" })
	harness.Equal(t, "split", [3]any{split.Inputs, split.Outputs, split.Discarded},
		[3]any{[]harness.KindCount{{Kind: "text", Count: 1}}, []harness.KindCount{{Kind: "chunk", Count: 50}}, 0})
	embed := harness.Find(t, detail.Steps, "step embed", func(s harness.RunStep) bool { return s.Name == "embed" })
	harness.Equal(t, "embed", [4]any{harness.Deref(t, embed.ParentSpanRef, "parentSpanRef"), embed.Inputs, embed.Outputs, embed.Discarded},
		[4]any{harness.SpanOf(3), []harness.KindCount{{Kind: "chunk", Count: 2}}, []harness.KindCount{{Kind: "vector", Count: 2}}, 0})
	harness.Equal(t, "discarded by dedup", harness.Find(t, detail.Steps, "step dedup", func(s harness.RunStep) bool { return s.Name == "dedup" }).Discarded, 1)
}

func attemptText(attempt *int) string {
	if attempt == nil {
		return "-"
	}
	return fmt.Sprint(*attempt)
}

// checkForwardGraph checks the run graph, forward: the split of 50 chunks is one group, and a group that is expanded
// keeps the steps after it. A small run ends at the turn that retrieved its chunk.
func (f *runsFixture) checkForwardGraph(t *testing.T, pdf harness.PipelineRun) {
	forward := func(query string) provGraph {
		return provenance(t, f.s, f.cred, f.tenant, "start=run&run="+pdf.Ref+query)
	}
	grouped := forward("")
	harness.Equal(t, "direction", grouped.Direction, "forward")
	var groups []string
	for _, n := range grouped.nodesOf("group") {
		groups = append(groups, nodeLabel(n))
	}
	assertContainsAll(t, "groups", groups, "group:50 chunk")
	if len(grouped.Nodes) > 40 {
		t.Errorf("%d nodes, want at most 40", len(grouped.Nodes))
	}
	// C2: the group is a node of passage: what comes after the 50 chunks stays in the graph.
	assertContainsAll(t, "steps", grouped.stepNames(), "split", "embed", "dedup")
	var kinds []string
	for _, n := range grouped.nodesOf("artifact") {
		kinds = append(kinds, harness.Deref(t, n.Kind, "kind of "+n.ID))
	}
	assertContainsAll(t, "artifact kinds", kinds, "vector", "unique")
	group := harness.First(t, grouped.nodesOf("group"), "group nodes")
	reachesTurn := slices.ContainsFunc(grouped.Edges, func(e provEdge) bool {
		return e.Kind == "consumption" && e.From == group.ID && slices.ContainsFunc(grouped.Nodes, func(n provNode) bool { return n.ID == e.To && n.Type == "turn" })
	})
	harness.Equal(t, "the group reaches a turn", reachesTurn, true)
	harness.Equal(t, "nodes cut", grouped.Bounds.NodesCut, 0)
	// The failed attempt is an input that ended in failure; the retry went on.
	var ended []string
	for _, e := range grouped.Edges {
		if e.Ended != nil {
			ended = append(ended, *e.Ended)
		}
	}
	assertContainsAll(t, "ended edges", ended, "failed")
	harness.Equal(t, "depth reached", forward("&depth=1").Bounds.DepthReached, true)

	f.checkExpandedGroup(t, forward("&expand="+url.QueryEscape(group.GroupKey)), group)

	mini := provenance(t, f.s, f.cred, f.tenant, "start=run&run="+harness.RunLabeled(t, f.list.Items, "mini").Ref)
	_, edges := graphShape(mini)
	if want := fmt.Sprintf("chunk:m-1@h:%s (current) > turn [version]", hashOf(100)); !slices.Contains(edges, want) {
		t.Errorf("no edge %q in %v", want, edges)
	}
}

// checkExpandedGroup checks that the members that do not fit stay in a remainder group, and the steps after them are not lost.
func (f *runsFixture) checkExpandedGroup(t *testing.T, expanded provGraph, group provNode) {
	if len(expanded.Nodes) > 40 {
		t.Errorf("%d nodes, want at most 40", len(expanded.Nodes))
	}
	if expanded.Bounds.NodesCut <= 0 {
		t.Errorf("nodes cut %d, want some", expanded.Bounds.NodesCut)
	}
	remainder := harness.Find(t, expanded.nodesOf("group"), "remainder group", func(n provNode) bool { return n.GroupKey == group.GroupKey })
	if remainder.Count <= 0 {
		t.Errorf("remainder of %d members, want some", remainder.Count)
	}
	assertContainsAll(t, "steps", expanded.stepNames(), "split", "embed", "dedup")
	if len(expanded.nodesOf("turn")) == 0 {
		t.Error("the expanded graph has no turn")
	}
	shown := 0
	for _, n := range expanded.nodesOf("artifact") {
		if n.Kind != nil && *n.Kind == "chunk" {
			shown++
		}
	}
	if shown <= 0 {
		t.Error("the expanded graph shows no chunk")
	}
	harness.Equal(t, "shown chunks and remainder", shown+remainder.Count, group.Count)
}

// checkVersions checks a chunk rewritten after a turn read it: the node the turn read is replaced; and a chunk that a
// step dropped.
func (f *runsFixture) checkVersions(t *testing.T) {
	replaced := itemChain(t, f.s, f.cred, f.tenant, "2", "")
	harness.Equal(t, "start", replaced.matchText(), "version")
	starts := replaced.startArtifacts()
	var labels []string
	for _, n := range starts {
		labels = append(labels, nodeLabel(n))
	}
	harness.Equal(t, "start nodes", labels, []string{fmt.Sprintf("chunk:c-1@h:%s* (replaced)", hashOf(1))})
	harness.Equal(t, "now version label", harness.First(t, starts, "start nodes").NowVersionLabel, (*string)(nil))
	// Forward from the artifact reaches that turn too. C3: only the turn that read this version hangs on it, not the
	// one that read h:777.
	artifact := provenance(t, f.s, f.cred, f.tenant, "start=artifact&kind=chunk&ref=c-1&version="+url.QueryEscape("h:"+hashOf(1))+"&direction=forward")
	harness.Equal(t, "turns of the version", len(artifact.nodesOf("turn")), 1)
	// c-5 went into dedup, which kept two of three by pairs: the edge into the step says it was dropped.
	dropped := provenance(t, f.s, f.cred, f.tenant, "start=artifact&kind=chunk&ref=c-5&direction=forward")
	_, edges := graphShape(dropped)
	if want := fmt.Sprintf("chunk:c-5@h:%s* > step dedup [discarded]", hashOf(5)); !slices.Contains(edges, want) {
		t.Errorf("no edge %q in %v", want, edges)
	}
}

type ledgerCount struct {
	Spans  int `db:"spans"`
	Traces int `db:"traces"`
}

type receivedValue struct {
	Spans  int `json:"spans"`
	Traces int `json:"traces"`
	ByDay  []struct {
		Spans int `json:"spans"`
	} `json:"byDay"`
}

// checkHealth checks that each figure of Health, data side, agrees with the view it links to or with the tables.
func (f *runsFixture) checkHealth(t *testing.T) {
	harness.Exec(t, `update api_key set last_rejected_at = now(), last_rejection_reason = 'revoked' where id = $1`, f.tenant.KeyID)
	h := healthOf(t, f.s, f.cred, f.tenant)
	ledger := harness.One[ledgerCount](t, `
		select count(*)::int as spans, count(distinct trace_id)::int as traces from evidence_event
		where tenant_id = $1 and project_id = $2 and environment_id = $3 and kind = 'span'`,
		f.tenant.TenantID, f.tenant.ProjectID, f.tenant.EnvironmentID)
	received := figureValue[receivedValue](t, h.Data.Ingest.Received)
	harness.Equal(t, "received", ledgerCount{Spans: received.Spans, Traces: received.Traces}, ledger)
	byDay := 0
	for _, d := range received.ByDay {
		byDay += d.Spans
	}
	harness.Equal(t, "received by day", byDay, ledger.Spans)
	if h.Data.Ingest.LastReceived.Agent == nil {
		t.Error("no last received agent")
	}
	rejections := figureValue[[]struct {
		KeyID  string `json:"keyId"`
		Reason string `json:"reason"`
	}](t, h.Data.Ingest.Rejections)
	if len(rejections) != 1 || rejections[0].KeyID != f.tenant.KeyID || rejections[0].Reason != "revoked" {
		t.Errorf("rejections: %+v, want the revoked key", rejections)
	}
	// Runs and failed runs are the ones of the list and of its failed filter.
	pipelines := h.Data.Pipelines
	runs := figureValue[struct {
		Total int `json:"total"`
	}](t, pipelines.Runs)
	harness.Equal(t, "runs", runs.Total, len(f.list.Items))
	failed := len(harness.PipelineRuns(t, f.s, f.cred, f.tenant, "status=failed").Items)
	harness.Equal(t, "failed runs", figureValue[ratio](t, pipelines.FailedRuns), ratio{Numerator: failed, Denominator: len(f.list.Items)})
	harness.Equal(t, "not through", [2]string{pipelines.NotThrough.Status, string(pipelines.NotThrough.Value)}, [2]string{"available", "0"})
	harness.Equal(t, "duration", pipelines.Duration.Status, "available")
	var last []string
	for _, r := range figureValue[struct {
		Runs []struct {
			Name *string `json:"name"`
		} `json:"runs"`
	}](t, pipelines.LastRuns).Runs {
		name := "(no name)"
		if r.Name != nil {
			name = *r.Name
		}
		last = append(last, name)
	}
	slices.Sort(last)
	harness.Equal(t, "last runs", last, []string{"broken", "mini", "page", "pdf-ingest"})
	f.checkHealthArtifacts(t, h)
}

// checkHealthArtifacts checks the artifacts figures: one artifact per declared id, by kind; no document was declared;
// the three index writes. Stale context cannot be judged here (no retrieval ids): unavailable with the reason, never 0.
func (f *runsFixture) checkHealthArtifacts(t *testing.T, h health) {
	created := figureValue[struct {
		ByKind []struct {
			Kind      string `json:"kind"`
			Artifacts int    `json:"artifacts"`
		} `json:"byKind"`
	}](t, h.Data.Artifacts.Created)
	kinds := map[string]int{}
	for _, k := range created.ByKind {
		kinds[k.Kind] = k.Artifacts
	}
	if kinds["chunk"] < 50 {
		t.Errorf("chunk artifacts: %d, want at least 50", kinds["chunk"])
	}
	harness.Equal(t, "page artifacts", kinds["page"], 1)
	docs := h.Data.Artifacts.DocumentsUpdated
	if docs.Status != "unavailable" || !docs.isNull() {
		t.Errorf("documents updated: %+v, want unavailable with no value", docs)
	}
	type writes struct {
		Written int `json:"written"`
		Deleted int `json:"deleted"`
	}
	harness.Equal(t, "chunk writes", figureValue[writes](t, h.Data.Artifacts.Chunks), writes{Written: 3})
	if !h.Data.Freshness.isNull() || h.Data.Freshness.Reason == "" {
		t.Errorf("freshness: %+v, want no value and a reason", h.Data.Freshness)
	}
}
