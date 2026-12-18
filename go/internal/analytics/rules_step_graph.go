package analytics

import (
	"sort"
	"strings"
	"unicode/utf16"
)

// The step graph of one pipeline run (port of server/analytics/step-graph.rules.ts), from the steps and artifacts the
// repo already loaded: one node per step name, `data` edges where an item flows from one name to another, `order`
// edges between siblings with no data between them, the items of the run and the path of one item. Pure.
// "The same item" is the rule of the provenance walk: the same kind and ref, and the same version key, where ""
// stands for every version.

const (
	maxRunSteps   = 2000
	maxPathItems  = 500
	maxParentHops = 32
	// noTime sorts after any time text.
	noTime = "￿"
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
	n := RunGraphNode{ID: name, Name: name, Parent: mostCommon(f.parents), Executions: count, Failed: f.failed, Retried: f.retried,
		Status: "ok", StartedAt: f.startedAt, ServiceName: mostCommon(f.services)}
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
	list := make([]*dataEdge, 0, len(found))
	for _, e := range found {
		list = append(list, e)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].from != list[j].from {
			return list[i].from < list[j].from
		}
		return list[i].to < list[j].to
	})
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
		edges = append(edges, RunGraphEdge{ID: id, From: e.from, To: e.to, Kind: "data", Items: countKinds(kinds),
			Container: containers[e.from] || containers[e.to]})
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

func compareItemKeys(a, b *modelItem) int {
	return compareItemPos(a, [3]string{b.kind, b.ref, b.versionKey})
}

// compareItemPos is the order of an item against a position (kind, ref, version key).
func compareItemPos(a *modelItem, b [3]string) int {
	for i, x := range [3]string{a.kind, a.ref, a.versionKey} {
		if c := strings.Compare(x, b[i]); c != 0 {
			return c
		}
	}
	return 0
}

func (m *runModel) nodesOf(execs map[int]bool) []string { return nodeSetOf(m.nodeOf, execs) }

// itemName is the visible name of an artifact (`displayName` of the shared contract, artifact entities only).
func itemName(kind, ref string, plainValueHash bool) string {
	if kind == "" && plainValueHash {
		return "hashed value"
	}
	trimmed := strings.TrimSpace(ref)
	if kind == "" {
		if trimmed == "" {
			return "Value"
		}
		return firstUTF16Units(trimmed, 256)
	}
	k := strings.TrimSpace(kind)
	if k == "" {
		k = "artifact"
	}
	if trimmed == "" {
		return k
	}
	return k + " " + trimmed
}

// firstUTF16Units is s cut to n UTF-16 code units (as `slice(0, n)` in the browser and Node).
func firstUTF16Units(s string, n int) string {
	units := 0
	for i, r := range s {
		w := len(utf16.Encode([]rune{r}))
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}

func (m *runModel) itemView(i *modelItem) RunItem {
	return RunItem{Kind: i.kind, Ref: i.ref, VersionKey: i.versionKey, VersionLabel: i.versionLabel,
		Name:       itemName(i.kind, i.ref, i.kind == "" && i.versionKey == "h:"+i.ref),
		ProducedBy: m.nodesOf(i.producers), ConsumedBy: m.nodesOf(i.consumers)}
}

// runKinds are the kinds of the items of the whole run.
func (m *runModel) runKinds() []artifactCount {
	kinds := make([]string, len(m.items))
	for i, it := range m.items {
		kinds[i] = it.kind
	}
	return countKinds(kinds)
}

// itemsFilter is the filters of a page of items.
type itemsFilter struct {
	Kind, Edge, Step *string
	// After is the position after which the page starts: kind, ref and version key of the last item before it.
	After *[3]string
	Limit int
}

// keeps is true when the item passes the filters of a page.
func (m *runModel) keeps(i *modelItem, f itemsFilter, onEdge map[string]bool) bool {
	atStep := func(execs map[int]bool) bool {
		for e := range execs {
			if m.nodeOf[e] == *f.Step {
				return true
			}
		}
		return false
	}
	switch {
	case f.Kind != nil && i.kind != *f.Kind:
	case onEdge != nil && !onEdge[i.key]:
	case f.Step != nil && !atStep(i.producers) && !atStep(i.consumers):
	case f.After != nil && compareItemPos(i, *f.After) <= 0:
	default:
		return true
	}
	return false
}

// itemsPage is a page of items in the order kind, ref, version key; next is the position after its last item when more follow.
func (m *runModel) itemsPage(f itemsFilter) (items []RunItem, next *[3]string) {
	var onEdge map[string]bool
	if f.Edge != nil {
		onEdge = m.edgeItems[*f.Edge]
		if onEdge == nil {
			onEdge = map[string]bool{}
		}
	}
	var keep []*modelItem
	for _, i := range m.items {
		if m.keeps(i, f, onEdge) {
			keep = append(keep, i)
		}
	}
	page := keep
	if len(page) > f.Limit {
		page = page[:f.Limit]
	}
	items = make([]RunItem, len(page))
	for i, it := range page {
		items[i] = m.itemView(it)
	}
	if len(page) > 0 && len(keep) > f.Limit {
		last := page[len(page)-1]
		next = &[3]string{last.kind, last.ref, last.versionKey}
	}
	return items, next
}

// RunPathExecution is a step execution on the path of an item.
type RunPathExecution struct {
	Node    string
	TraceID string
	SpanID  string
}

// RunPathEnd is a place where the path stops: the node and the kind of the item.
type RunPathEnd struct {
	Node string `json:"node"`
	Kind string `json:"kind"`
}

// runItemPath is an item path before the repo adds the span link of each execution.
type runItemPath struct {
	Nodes      []string
	Edges      []string
	Items      []RunItem
	Executions []RunPathExecution
	Ends       []RunPathEnd
	Truncated  bool
}

type pathStart struct {
	Kind, Ref string
	Version   *string
}

type pathState struct {
	items     map[string]*modelItem
	execs     map[int]bool
	ends      map[string]RunPathEnd
	truncated bool
}

func (m *runModel) addEnd(st *pathState, e int, kind string) {
	node := m.nodeOf[e]
	st.ends[node+keySep+kind] = RunPathEnd{Node: node, Kind: kind}
}

type reachFn func(item *modelItem)

// feeding are the inputs that feed item, from the executions that output it.
func (m *runModel) feeding(st *pathState, item *modelItem, reach reachFn) {
	for _, e := range sortedInts(item.producers) {
		st.execs[e] = true
		l := m.links(e)
		for _, i := range l.fedBy[item] {
			reach(i)
		}
		if l.freeSet[item] {
			for _, i := range l.inputs {
				reach(i)
			}
		}
	}
}

// derived are the outputs the executions that take item derive from it; where it gets no further the path ends.
func (m *runModel) derived(st *pathState, item *modelItem, reach reachFn) {
	for _, e := range sortedInts(item.consumers) {
		st.execs[e] = true
		l := m.links(e)
		paired := l.reaches[item]
		for _, o := range paired {
			reach(o)
		}
		for _, o := range l.free {
			reach(o)
		}
		if len(paired) == 0 && len(l.free) == 0 {
			m.addEnd(st, e, item.kind)
		}
	}
	if len(item.consumers) == 0 {
		for _, e := range sortedInts(item.producers) {
			m.addEnd(st, e, item.kind)
		}
	}
}

func sortedInts(set map[int]bool) []int {
	out := make([]int, 0, len(set))
	for e := range set {
		out = append(out, e)
	}
	sort.Ints(out)
	return out
}

// walkPath is one direction of the closure from starts, bounded by cap items: nothing is queued past it.
func (m *runModel) walkPath(st *pathState, starts []*modelItem, forward bool, limit int) {
	seen := map[string]bool{}
	admitted := map[string]bool{}
	for k := range st.items {
		admitted[k] = true
	}
	for _, i := range starts {
		seen[i.key] = true
		admitted[i.key] = true
	}
	queue := append([]*modelItem(nil), starts...)
	reach := func(n *modelItem) {
		if seen[n.key] {
			return
		}
		if len(admitted) >= limit && !admitted[n.key] {
			st.truncated = true
			return
		}
		seen[n.key] = true
		admitted[n.key] = true
		queue = append(queue, n)
	}
	for head := 0; head < len(queue); head++ {
		item := queue[head]
		st.items[item.key] = item
		if forward {
			m.derived(st, item, reach)
		} else {
			m.feeding(st, item, reach)
		}
	}
}

// pathEdges are the data edges between executions of the path that carry an item of the path.
func (m *runModel) pathEdges(st *pathState) []string {
	edges := map[string]bool{}
	for _, i := range st.items {
		m.addItemEdges(st, i, edges)
	}
	out := make([]string, 0, len(edges))
	for e := range edges {
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}

func (m *runModel) addItemEdges(st *pathState, i *modelItem, edges map[string]bool) {
	for p := range i.producers {
		for c := range i.consumers {
			if !st.execs[p] || !st.execs[c] {
				continue
			}
			if id, ok := m.dataEdge[m.nodeOf[p]+keySep+m.nodeOf[c]]; ok {
				edges[id] = true
			}
		}
	}
}

// itemPath is the lineage of an item inside the run: forward through the executions that take it and the items they
// reach, backward through the executions that output it and the inputs that feed them. Nil when the run has no such
// item. The closure stops at limit items (Truncated).
func (m *runModel) itemPath(start pathStart, limit int) *runItemPath {
	var starts []*modelItem
	for _, i := range m.items {
		if i.kind == start.Kind && i.ref == start.Ref && (start.Version == nil || i.versionKey == *start.Version) {
			starts = append(starts, i)
		}
	}
	if len(starts) == 0 {
		return nil
	}
	st := &pathState{items: map[string]*modelItem{}, execs: map[int]bool{}, ends: map[string]RunPathEnd{}}
	m.walkPath(st, starts, true, limit)
	m.walkPath(st, starts, false, limit)
	pathItems := make([]*modelItem, 0, len(st.items))
	for _, i := range st.items {
		pathItems = append(pathItems, i)
	}
	sort.Slice(pathItems, func(a, b int) bool { return compareItemKeys(pathItems[a], pathItems[b]) < 0 })
	views := make([]RunItem, len(pathItems))
	for i, it := range pathItems {
		views[i] = m.itemView(it)
	}
	execIdx := sortedInts(st.execs)
	sort.SliceStable(execIdx, func(a, b int) bool {
		return textOr(m.steps[execIdx[a]].StartedText, noTime) < textOr(m.steps[execIdx[b]].StartedText, noTime)
	})
	executions := make([]RunPathExecution, len(execIdx))
	for i, e := range execIdx {
		executions[i] = RunPathExecution{Node: m.nodeOf[e], TraceID: m.steps[e].TraceID, SpanID: m.steps[e].SpanID}
	}
	ends := make([]RunPathEnd, 0, len(st.ends))
	for _, e := range st.ends {
		ends = append(ends, e)
	}
	sort.Slice(ends, func(a, b int) bool {
		if ends[a].Node != ends[b].Node {
			return ends[a].Node < ends[b].Node
		}
		return ends[a].Kind < ends[b].Kind
	})
	return &runItemPath{Nodes: m.nodesOf(st.execs), Edges: m.pathEdges(st), Items: views, Executions: executions, Ends: ends, Truncated: st.truncated}
}
