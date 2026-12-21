package analytics

import (
	"cmp"
	"maps"
	"slices"
	"sort"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// RunPathExecution is a step execution on the path of an item.
type RunPathExecution struct {
	Node    string
	TraceID string
	SpanID  string
	Seq     int64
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

// pathDirection is the way a path walk follows the items: to what they feed, or to what feeds them.
type pathDirection int

const (
	pathForward pathDirection = iota
	pathBackward
)

// walkPath is one direction of the closure from starts, bounded by limit items: nothing is queued past it.
func (m *runModel) walkPath(st *pathState, starts []*modelItem, dir pathDirection, limit int) {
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
		if dir == pathForward {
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
	m.walkPath(st, starts, pathForward, limit)
	m.walkPath(st, starts, pathBackward, limit)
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
		executions[i] = RunPathExecution{Node: m.nodeOf[e], TraceID: m.steps[e].TraceID, SpanID: m.steps[e].SpanID, Seq: m.steps[e].Seq}
	}
	ends := slicesx.NonNil(slices.Collect(maps.Values(st.ends)))
	slices.SortStableFunc(ends, func(a, b RunPathEnd) int { return cmp.Or(cmp.Compare(a.Node, b.Node), cmp.Compare(a.Kind, b.Kind)) })
	return &runItemPath{Nodes: m.nodesOf(st.execs), Edges: m.pathEdges(st), Items: views, Executions: executions, Ends: ends, Truncated: st.truncated}
}
