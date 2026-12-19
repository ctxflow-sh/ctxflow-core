//go:build integration

// Package analytics tests the read API over pipelines and lineage: the provenance graph (the chain of an item, the walk
// of a run or an artifact, its freshness at the read), the runs of a pipeline (list, filters, groups, detail, step
// graph, items), the App calls, and the freshness of retrieved items (stale context, omissions, metrics). The data is
// written through POST /v1/traces, then read over HTTP; the database is read only to align what the API cannot set.
package analytics

import (
	"fmt"
	"slices"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// atRead is the verdict on one artifact at the time the item was read.
type atRead struct {
	State             string  `json:"state"`
	Reason            string  `json:"reason"`
	NewerVersionLabel *string `json:"newerVersionLabel"`
	NewerAt           *string `json:"newerAt"`
	NewerStepID       *string `json:"newerStepId"`
}

// candidates says how many artifacts an item could be.
type candidates struct {
	Candidates int `json:"candidates"`
}

// provNode is a node of the provenance graph of any type: artifact, step, turn or group.
type provNode struct {
	Type            string      `json:"type"`
	ID              string      `json:"id"`
	Name            string      `json:"name"`
	Kind            *string     `json:"kind"`
	Ref             string      `json:"ref"`
	Start           bool        `json:"start"`
	VersionKey      *string     `json:"versionKey"`
	VersionState    string      `json:"versionState"`
	NowVersionLabel *string     `json:"nowVersionLabel"`
	Attempt         *int        `json:"attempt"`
	Status          string      `json:"status"`
	Superseded      bool        `json:"superseded"`
	SpanID          string      `json:"spanId"`
	Count           int         `json:"count"`
	GroupKey        string      `json:"groupKey"`
	Of              string      `json:"of"`
	Ambiguous       *candidates `json:"ambiguous"`
	AtRead          *atRead     `json:"atRead"`
}

// provEdge is an edge of the provenance graph.
type provEdge struct {
	ID         string  `json:"id"`
	From       string  `json:"from"`
	To         string  `json:"to"`
	Kind       string  `json:"kind"`
	Match      *string `json:"match"`
	Ended      *string `json:"ended"`
	Confidence *string `json:"confidence"`
}

type provBounds struct {
	Depth        int  `json:"depth"`
	DepthReached bool `json:"depthReached"`
	HopsCut      bool `json:"hopsCut"`
	NodesCut     int  `json:"nodesCut"`
}

type provStart struct {
	Match *string `json:"match"`
}

type chainGap struct {
	StepID     string `json:"stepId"`
	Name       string `json:"name"`
	NotThrough int    `json:"notThrough"`
}

// chain is the freshness of the chain of an item at the read.
type chain struct {
	State        string     `json:"state"`
	Reason       string     `json:"reason"`
	At           *string    `json:"at"`
	StaleNodeIDs []string   `json:"staleNodeIds"`
	Unjudged     int        `json:"unjudged"`
	Gaps         []chainGap `json:"gaps"`
}

// provGraph is the provenance graph the API returns.
type provGraph struct {
	Direction    string     `json:"direction"`
	Instrumented bool       `json:"instrumented"`
	Start        provStart  `json:"start"`
	Bounds       provBounds `json:"bounds"`
	Chain        *chain     `json:"chain"`
	Nodes        []provNode `json:"nodes"`
	Edges        []provEdge `json:"edges"`
}

// matchText is the match of the start of a graph.
func (g provGraph) matchText() string {
	if g.Start.Match == nil {
		return "null"
	}
	return *g.Start.Match
}

// provenance reads GET .../provenance?<query>.
func provenance(t testing.TB, s *harness.Server, cred harness.Credential, tenant harness.Tenant, query string) provGraph {
	t.Helper()
	return harness.OK[provGraph](t, harness.Get(t, s, cred, tenant.API()+"/provenance?"+query))
}

// nodeLabel is a node as one line: kind:ref@version for an artifact (* for a start, the state when known), the name of
// a step, "turn", or group:<n> <kind>.
func nodeLabel(n provNode) string {
	switch n.Type {
	case "artifact":
		version := "-"
		if n.VersionKey != nil {
			version = *n.VersionKey
		}
		label := fmt.Sprintf("%s:%s@%s", harness.TextOr(n.Kind, "null"), n.Ref, version)
		if n.Start {
			label += "*"
		}
		if n.VersionState != "unknown" {
			label += " (" + n.VersionState + ")"
		}
		return label
	case "step":
		label := "step " + n.Name
		if n.Attempt != nil {
			label += fmt.Sprintf(" #%d", *n.Attempt)
		}
		if n.Status == "failed" {
			label += " failed"
		}
		if n.Superseded {
			label += " superseded"
		}
		return label
	case "turn":
		return "turn"
	default:
		kind := n.Of
		if n.Kind != nil {
			kind = *n.Kind
		}
		return fmt.Sprintf("group:%d %s", n.Count, kind)
	}
}

// graphShape is the nodes of the graph as sorted lines, and its edges as sorted lines "from > to [match]" (the match
// of a consumption, else how a derivation ended or its confidence).
func graphShape(g provGraph) (nodes, edges []string) {
	label := map[string]string{}
	for _, n := range g.Nodes {
		label[n.ID] = nodeLabel(n)
		nodes = append(nodes, nodeLabel(n))
	}
	for _, e := range g.Edges {
		how := e.Match
		if e.Kind != "consumption" {
			how = e.Ended
			if how == nil {
				how = e.Confidence
			}
		}
		edges = append(edges, fmt.Sprintf("%s > %s [%s]", label[e.From], label[e.To], harness.TextOr(how, "null")))
	}
	slices.Sort(nodes)
	slices.Sort(edges)
	return nodes, edges
}

// nodesOf lists the nodes of the graph of a type.
func (g provGraph) nodesOf(typ string) []provNode {
	var out []provNode
	for _, n := range g.Nodes {
		if n.Type == typ {
			out = append(out, n)
		}
	}
	return out
}

// startArtifacts lists the artifact nodes that start the graph.
func (g provGraph) startArtifacts() []provNode {
	var out []provNode
	for _, n := range g.nodesOf("artifact") {
		if n.Start {
			out = append(out, n)
		}
	}
	return out
}

// stepNames lists the names of the step nodes, sorted.
func (g provGraph) stepNames() []string {
	var names []string
	for _, n := range g.nodesOf("step") {
		names = append(names, n.Name)
	}
	slices.Sort(names)
	return names
}

// artifactNamed finds the artifact node with the ref and fails the test when there is none.
func (g provGraph) artifactNamed(t testing.TB, ref string) provNode {
	t.Helper()
	return harness.Find(t, g.Nodes, "artifact node "+ref, func(n provNode) bool { return n.Type == "artifact" && n.Ref == ref })
}

// conversationSummary and turnSummary are the parts of the conversation reads the tests use.
type conversationSummary struct {
	Ref string `json:"ref"`
	Key string `json:"key"`
}

type page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

// readTurnOf finds the turn of the conversation "s-<label>" that ChunkReadBody posts, and the ref of its first tool
// call, through the API.
func readTurnOf(t testing.TB, s *harness.Server, cred harness.Credential, tenant harness.Tenant, label string) (turnRef, call string) {
	t.Helper()
	conversations := harness.OK[page[conversationSummary]](t, harness.Get(t, s, cred, tenant.API()+"/conversations?"+harness.Window+"&limit=100"))
	conversation := harness.Find(t, conversations.Items, "conversation s-"+label, func(c conversationSummary) bool { return c.Key == "s-"+label })
	turns := harness.OK[page[struct {
		Ref string `json:"ref"`
	}]](t, harness.Get(t, s, cred, tenant.API()+"/conversations/"+conversation.Ref+"/turns"))
	first := harness.First(t, turns.Items, "turns of s-"+label)
	detail := harness.TurnOf(t, s, cred, tenant, first.Ref)
	return first.Ref, harness.First(t, detail.ToolCalls, "tool calls of "+first.Ref).SpanRef
}

// itemChain reads the graph of the item at rank of the first tool call of the read "label".
func itemChain(t testing.TB, s *harness.Server, cred harness.Credential, tenant harness.Tenant, label, extra string) provGraph {
	t.Helper()
	turnRef, call := readTurnOf(t, s, cred, tenant, label)
	return provenance(t, s, cred, tenant, fmt.Sprintf("start=item&turn=%s&call=%s&rank=0%s", turnRef, call, extra))
}
