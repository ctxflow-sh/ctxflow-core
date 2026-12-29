package analytics

import (
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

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
		return wire.UTF16Prefix(trimmed, 256)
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

func (m *runModel) itemView(i *modelItem) RunItem {
	return RunItem{
		Kind: i.kind, Ref: i.ref, VersionKey: i.versionKey, VersionLabel: i.versionLabel,
		Name:       itemName(i.kind, i.ref, i.kind == "" && i.versionKey == "h:"+i.ref),
		ProducedBy: m.nodesOf(i.producers), ConsumedBy: m.nodesOf(i.consumers),
	}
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

// decodeItemCursor is the position of an item cursor: the kind, ref and version key of the last item of a page.
func decodeItemCursor(cursor string) (*[3]string, bool) {
	parts := decodeCursor(cursor)
	if len(parts) != 3 {
		return nil, false
	}
	var out [3]string
	for i, p := range parts {
		s, ok := p.(string)
		if !ok {
			return nil, false
		}
		out[i] = s
	}
	return &out, true
}
