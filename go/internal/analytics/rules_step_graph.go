package analytics

import (
	"cmp"
	"maps"
	"slices"
	"sort"
	"strings"
)

// The step graph of one pipeline run, from the steps and artifacts the
// repo already loaded: one node per step name, `data` edges where an item flows from one name to another, `order`
// edges between siblings with no data between them, the items of the run and the path of one item. Pure.
// "The same item" is the rule of the provenance walk: the same kind and ref, and the same version key, where ""
// stands for every version.

const (
	maxRunSteps   = 2000
	maxPathItems  = 500
	maxParentHops = 32
	// noTime sorts after any time text: U+FFFF is above every character a stored time text holds.
	noTime = "\uffff"
)

// parentSpan is a span as the parent walk reads it.
type parentSpan struct {
	ParentSpanID *string
	IsStep       bool
}

// stepAncestorOf is the span id of the nearest ancestor of spanID that is a step, walking `parent_span_id` inside one
// trace (non-step spans in between are skipped); nil when the walk finds none.
func stepAncestorOf(spanID string, spans map[string]parentSpan) *string {
	var id *string
	if s, ok := spans[spanID]; ok {
		id = s.ParentSpanID
	}
	for hop := 0; hop < maxParentHops && id != nil; hop++ {
		parent, ok := spans[*id]
		if !ok {
			return nil
		}
		if parent.IsStep {
			return id
		}
		id = parent.ParentSpanID
	}
	return nil
}

type mentionPair struct{ Input, Output versionRef }

// graphStep is one execution of a step, with what it takes and outputs. A writer is a lineage span that is not a step
// (`data.write`): it makes no node and Name is the step it runs in.
type graphStep struct {
	TraceID, SpanID, Name string
	ParentSpanID          *string
	Seq                   int64 // ledger seq of the current version of the span
	Writer, Failed        bool
	Superseded            bool
	StartedText           *string
	StartedISO, EndedISO  *string
	EndedText             *string
	ServiceName           *string
	Inputs, Outputs       []versionRef
	Pairs                 []mentionPair
}

// RunGraphNode is a node of the step graph: one step name of the run.
type RunGraphNode struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Parent      *string `json:"parent" nullable:"true"`
	Executions  int     `json:"executions"`
	Failed      int     `json:"failed"`
	Retried     int     `json:"retried"`
	Status      string  `json:"status" enum:"ok,failed"`
	StartedAt   string  `json:"startedAt"`
	EndedAt     *string `json:"endedAt" nullable:"true"`
	ServiceName *string `json:"serviceName" nullable:"true"`
}

// RunGraphEdge is an edge of the step graph: `data` or `order`.
type RunGraphEdge struct {
	ID        string          `json:"id"`
	From      string          `json:"from"`
	To        string          `json:"to"`
	Kind      string          `json:"kind" enum:"data,order"`
	Items     []artifactCount `json:"items"`
	Container bool            `json:"container"`
}

// RunItem is an item the run generated and the nodes that output and take it.
type RunItem struct {
	Kind         string   `json:"kind"`
	Ref          string   `json:"ref"`
	VersionKey   string   `json:"versionKey"`
	VersionLabel *string  `json:"versionLabel" nullable:"true"`
	Name         string   `json:"name"`
	ProducedBy   []string `json:"producedBy"`
	ConsumedBy   []string `json:"consumedBy"`
}

type modelItem struct {
	key          string
	kind, ref    string
	versionKey   string
	versionLabel *string
	producers    map[int]bool
	consumers    map[int]bool
}

// execLinks is what one execution derives, without the product of its inputs and outputs.
type execLinks struct {
	inputs  []*modelItem
	reaches map[*modelItem][]*modelItem
	fedBy   map[*modelItem][]*modelItem
	free    []*modelItem
	freeSet map[*modelItem]bool
}

// runModel is the graph and everything the reads of one run share.
type runModel struct {
	Nodes []RunGraphNode
	Edges []RunGraphEdge
	items []*modelItem
	steps []graphStep
	// nodeOf is the node id of each execution (index of steps).
	nodeOf []string
	// edgeItems are the item keys that flow on each data edge, by edge id.
	edgeItems map[string]map[string]bool
	// dataEdge is the data edge id by from and to node.
	dataEdge map[string]string
	links    func(e int) *execLinks
}

type itemBuilder struct {
	items    map[string]*modelItem
	specific map[string]*[]versionLabelEntry
}

type versionLabelEntry struct {
	key   string
	label *string
}

// noteVersion records the named version of an artifact; the first label seen for a version stays.
func (b *itemBuilder) noteVersion(m versionRef) {
	entries := b.specific[m.artifactKey()]
	if entries == nil {
		entries = &[]versionLabelEntry{}
		b.specific[m.artifactKey()] = entries
	}
	for i := range *entries {
		if (*entries)[i].key == m.VersionKey {
			if (*entries)[i].label == nil {
				(*entries)[i].label = m.VersionLabel
			}
			return
		}
	}
	*entries = append(*entries, versionLabelEntry{m.VersionKey, m.VersionLabel})
}

func newItemBuilder(steps []graphStep) *itemBuilder {
	b := &itemBuilder{items: map[string]*modelItem{}, specific: map[string]*[]versionLabelEntry{}}
	for _, s := range steps {
		for _, list := range [][]versionRef{s.Inputs, s.Outputs} {
			for _, m := range list {
				if m.VersionKey != "" {
					b.noteVersion(m)
				}
			}
		}
	}
	return b
}

func (b *itemBuilder) itemOf(m versionRef, versionKey string) *modelItem {
	key := m.artifactKey() + keySep + versionKey
	if known, ok := b.items[key]; ok {
		return known
	}
	made := &modelItem{key: key, kind: m.Kind, ref: m.Ref, versionKey: versionKey, producers: map[int]bool{}, consumers: map[int]bool{}}
	if versionKey != "" {
		if entries := b.specific[m.artifactKey()]; entries != nil {
			for _, e := range *entries {
				if e.key == versionKey {
					made.versionLabel = e.label
				}
			}
		}
	}
	b.items[key] = made
	return made
}

// resolve: a mention with no version stands for every named version of its artifact.
func (b *itemBuilder) resolve(m versionRef) []*modelItem {
	if entries := b.specific[m.artifactKey()]; m.VersionKey == "" && entries != nil {
		keys := make([]string, len(*entries))
		for i, e := range *entries {
			keys[i] = e.key
		}
		sort.Strings(keys)
		out := make([]*modelItem, len(keys))
		for i, k := range keys {
			out[i] = b.itemOf(m, k)
		}
		return out
	}
	return []*modelItem{b.itemOf(m, m.VersionKey)}
}

func execLinksOf(s graphStep, resolve func(versionRef) []*modelItem) *execLinks {
	l := &execLinks{reaches: map[*modelItem][]*modelItem{}, fedBy: map[*modelItem][]*modelItem{}, freeSet: map[*modelItem]bool{}}
	for _, m := range s.Inputs {
		l.inputs = append(l.inputs, resolve(m)...)
	}
	paired := map[string]bool{}
	for _, p := range s.Pairs {
		paired[p.Output.itemKey()] = true
		for _, in := range resolve(p.Input) {
			for _, out := range resolve(p.Output) {
				l.reaches[in] = append(l.reaches[in], out)
				l.fedBy[out] = append(l.fedBy[out], in)
			}
		}
	}
	for _, m := range s.Outputs {
		if paired[m.itemKey()] {
			continue
		}
		for _, o := range resolve(m) {
			l.free = append(l.free, o)
			l.freeSet[o] = true
		}
	}
	return l
}

// mostCommon is the most common value; a tie goes to the one that comes first.
func mostCommon(values []string) *string {
	count := map[string]int{}
	var order []string
	for _, v := range values {
		if _, ok := count[v]; !ok {
			order = append(order, v)
		}
		count[v]++
	}
	var best *string
	for i := range order {
		if best == nil || count[order[i]] > count[*best] {
			best = &order[i]
		}
	}
	return best
}

type firstRun struct{ start, end string }

func textOr(p *string, or string) string {
	if p == nil {
		return or
	}
	return *p
}

// nodeFigures is what the executions of one step name add up to.
type nodeFigures struct {
	parents, services, ends []string
	failed, retried         int
	startedAt               string
}

// enclosingName is the name of the step the execution runs in when it is another name; "" otherwise.
func enclosingName(s graphStep, name string, nameOfSpan map[string]string) string {
	if s.ParentSpanID == nil {
		return ""
	}
	if p, ok := nameOfSpan[s.TraceID+"/"+*s.ParentSpanID]; ok && p != name {
		return p
	}
	return ""
}

func figuresOf(list []graphStep, name string, nameOfSpan map[string]string) nodeFigures {
	var f nodeFigures
	for _, s := range list {
		if p := enclosingName(s, name, nameOfSpan); p != "" {
			f.parents = append(f.parents, p)
		}
		if s.Failed && s.Superseded {
			f.retried++
		} else if s.Failed {
			f.failed++
		}
		if s.EndedISO != nil {
			f.ends = append(f.ends, *s.EndedISO)
		}
		if s.ServiceName != nil {
			f.services = append(f.services, *s.ServiceName)
		}
		if f.startedAt == "" && s.StartedISO != nil {
			f.startedAt = *s.StartedISO
		}
	}
	return f
}

func nodeOfFigures(name string, count int, f nodeFigures) RunGraphNode {
	n := RunGraphNode{
		ID: name, Name: name, Parent: mostCommon(f.parents), Executions: count, Failed: f.failed, Retried: f.retried,
		Status: "ok", StartedAt: f.startedAt, ServiceName: mostCommon(f.services),
	}
	if f.failed > 0 {
		n.Status = "failed"
	}
	if len(f.ends) > 0 {
		sort.Strings(f.ends)
		last := f.ends[len(f.ends)-1]
		n.EndedAt = &last
	}
	return n
}

// groupByName groups the executions by step name, in order of first start; the names in order of first appearance.
func groupByName(steps []graphStep) (map[string][]graphStep, []string) {
	idx := make([]int, len(steps))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		return textOr(steps[idx[a]].StartedText, noTime) < textOr(steps[idx[b]].StartedText, noTime)
	})
	byName := map[string][]graphStep{}
	var names []string
	for _, i := range idx {
		s := steps[i]
		if _, ok := byName[s.Name]; !ok {
			names = append(names, s.Name)
		}
		byName[s.Name] = append(byName[s.Name], s)
	}
	return byName, names
}

// buildNodes are the nodes (one per step name, writers left out), the parent of each and its figures.
func buildNodes(all []graphStep) ([]RunGraphNode, map[string]firstRun) {
	var steps []graphStep
	nameOfSpan := map[string]string{}
	for _, s := range all {
		if !s.Writer {
			steps = append(steps, s)
			nameOfSpan[s.TraceID+"/"+s.SpanID] = s.Name
		}
	}
	byName, names := groupByName(steps)
	nodes := make([]RunGraphNode, 0, len(names))
	first := map[string]firstRun{}
	for _, name := range names {
		list := byName[name]
		first[name] = firstRun{textOr(list[0].StartedText, noTime), textOr(list[0].EndedText, noTime)}
		nodes = append(nodes, nodeOfFigures(name, len(list), figuresOf(list, name, nameOfSpan)))
	}
	return breakParentCycles(nodes), first
}

// breakParentCycles cuts a parent chain that loops at the node where the walk started.
func breakParentCycles(nodes []RunGraphNode) []RunGraphNode {
	parentOf := map[string]*string{}
	for _, n := range nodes {
		parentOf[n.ID] = n.Parent
	}
	for _, n := range nodes {
		seen := map[string]bool{n.ID: true}
		up := parentOf[n.ID]
		for up != nil && !seen[*up] {
			seen[*up] = true
			up = parentOf[*up]
		}
		if up != nil {
			parentOf[n.ID] = nil
		}
	}
	out := make([]RunGraphNode, len(nodes))
	for i, n := range nodes {
		n.Parent = parentOf[n.ID]
		out[i] = n
	}
	return out
}

// edgeID is unambiguous whatever the characters of the step names, opaque to the client.
func edgeID(kind, from, to string) string {
	return kind + ":" + encodeURIComponent(from) + ">" + encodeURIComponent(to)
}

// encodeURIComponent is JavaScript's: everything but letters, digits and -_.!~*'() is percent-encoded.
func encodeURIComponent(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_.!~*'()", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}

func nodeSetOf(nodeOf []string, execs map[int]bool) []string {
	seen := map[string]bool{}
	out := []string{}
	for e := range execs {
		if n := nodeOf[e]; !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

type dataEdge struct {
	from, to string
	items    []*modelItem
}

func addItemFlows(found map[string]*dataEdge, item *modelItem, nodeOf []string) {
	to := nodeSetOf(nodeOf, item.consumers)
	for _, from := range nodeSetOf(nodeOf, item.producers) {
		for _, target := range to {
			if from == target {
				continue
			}
			key := from + keySep + target
			e := found[key]
			if e == nil {
				e = &dataEdge{from: from, to: target}
				found[key] = e
			}
			e.items = append(e.items, item)
		}
	}
}

// collectDataEdges groups the items by the (producer node, consumer node) pair they flow on.
func collectDataEdges(items []*modelItem, nodeOf []string) []*dataEdge {
	found := map[string]*dataEdge{}
	for _, item := range items {
		addItemFlows(found, item, nodeOf)
	}
	list := slices.Collect(maps.Values(found))
	slices.SortStableFunc(list, func(a, b *dataEdge) int { return cmp.Or(cmp.Compare(a.from, b.from), cmp.Compare(a.to, b.to)) })
	return list
}

func buildDataEdges(items []*modelItem, nodeOf []string, containers map[string]bool) ([]RunGraphEdge, map[string]map[string]bool) {
	list := collectDataEdges(items, nodeOf)
	edgeItems := map[string]map[string]bool{}
	edges := make([]RunGraphEdge, 0, len(list))
	for _, e := range list {
		id := edgeID("data", e.from, e.to)
		keys := map[string]bool{}
		kinds := make([]string, len(e.items))
		for i, it := range e.items {
			keys[it.key] = true
			kinds[i] = it.kind
		}
		edgeItems[id] = keys
		edges = append(edges, RunGraphEdge{
			ID: id, From: e.from, To: e.to, Kind: "data", Items: countKinds(kinds),
			Container: containers[e.from] || containers[e.to],
		})
	}
	return edges, edgeItems
}

func firstOr(first map[string]firstRun, n RunGraphNode, pick func(firstRun) string) string {
	if f, ok := first[n.ID]; ok {
		return pick(f)
	}
	return noTime
}

// siblingsOf groups the nodes by parent.
func siblingsOf(nodes []RunGraphNode) map[string][]RunGraphNode {
	siblings := map[string][]RunGraphNode{}
	for _, n := range nodes {
		key := ""
		if n.Parent != nil {
			key = *n.Parent
		}
		siblings[key] = append(siblings[key], n)
	}
	return siblings
}

// buildOrderEdges are the order edges: each sibling to the next one (by first execution) when no data edge links them.
func buildOrderEdges(nodes []RunGraphNode, data []RunGraphEdge, first map[string]firstRun) []RunGraphEdge {
	linked := map[string]bool{}
	for _, e := range data {
		linked[e.From+keySep+e.To] = true
	}
	startOf := func(n RunGraphNode) string { return firstOr(first, n, func(f firstRun) string { return f.start }) }
	endOf := func(n RunGraphNode) string { return firstOr(first, n, func(f firstRun) string { return f.end }) }
	out := []RunGraphEdge{}
	for _, group := range siblingsOf(nodes) {
		sorted := append([]RunGraphNode(nil), group...)
		sort.SliceStable(sorted, func(i, j int) bool {
			a, b := sorted[i], sorted[j]
			if startOf(a) != startOf(b) {
				return startOf(a) < startOf(b)
			}
			if endOf(a) != endOf(b) {
				return endOf(a) < endOf(b)
			}
			return a.Name < b.Name
		})
		for i := 0; i+1 < len(sorted); i++ {
			a, b := sorted[i], sorted[i+1]
			if linked[a.ID+keySep+b.ID] || linked[b.ID+keySep+a.ID] {
				continue
			}
			out = append(out, RunGraphEdge{ID: edgeID("order", a.ID, b.ID), From: a.ID, To: b.ID, Kind: "order", Items: []artifactCount{}})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// linkItems records which executions produce and take each item.
func linkItems(b *itemBuilder, steps []graphStep) {
	for index, s := range steps {
		for _, m := range s.Outputs {
			for _, o := range b.resolve(m) {
				o.producers[index] = true
			}
		}
		for _, m := range s.Inputs {
			for _, i := range b.resolve(m) {
				i.consumers[index] = true
			}
		}
	}
}

func containerNodes(nodes []RunGraphNode) map[string]bool {
	containers := map[string]bool{}
	for _, n := range nodes {
		if n.Parent != nil {
			containers[*n.Parent] = true
		}
	}
	return containers
}

// buildRunModel is everything the three reads of a run need, built once from its executions.
func buildRunModel(steps []graphStep) *runModel {
	nodes, first := buildNodes(steps)
	nodeOf := make([]string, len(steps))
	for i, s := range steps {
		nodeOf[i] = s.Name
	}
	b := newItemBuilder(steps)
	linkItems(b, steps)
	containers := containerNodes(nodes)
	all := make([]*modelItem, 0, len(b.items))
	for _, it := range b.items {
		all = append(all, it)
	}
	sort.Slice(all, func(i, j int) bool { return compareItemKeys(all[i], all[j]) < 0 })
	data, edgeItems := buildDataEdges(all, nodeOf, containers)
	dataEdge := map[string]string{}
	for _, e := range data {
		dataEdge[e.From+keySep+e.To] = e.ID
	}
	memo := map[int]*execLinks{}
	edges := append(append([]RunGraphEdge{}, data...), buildOrderEdges(nodes, data, first)...)
	return &runModel{
		Nodes: nodes, Edges: edges, items: all, steps: steps, nodeOf: nodeOf, edgeItems: edgeItems, dataEdge: dataEdge,
		links: func(e int) *execLinks {
			if l, ok := memo[e]; ok {
				return l
			}
			l := execLinksOf(steps[e], b.resolve)
			memo[e] = l
			return l
		},
	}
}
