package cli

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
)

// The parameters that ask for a page, and the fields of an answer that say where the next one starts.
const (
	paramCursor = "cursor"
	paramOffset = "offset"

	fieldItems = "items"
	// fieldWindow is where an answer says the time window it was read over, which the server may have chosen.
	fieldWindow     = "window"
	fieldNextOffset = "nextOffset"
)

// forwardCursors are the fields that lead to the next page; backwardCursors the ones that lead back.
var (
	forwardCursors  = []string{"nextCursor", "olderCursor", fieldNextOffset}
	backwardCursors = []string{"prevCursor", "newerCursor"}
)

// page is where the list of an answer is.
type page struct {
	// path are the fields that lead from the answer to the object holding the list.
	path []string
	// list is the field of the list in that object, and cursor the one of the next page, empty when the list has none.
	list, cursor string
}

// paged is true for an operation that takes pages.
func paged(takes map[string]bool) bool { return takes[paramCursor] || takes[paramOffset] }

// setting is the value of a query parameter.
type setting struct{ param, value string }

// chosen are the values the server chose for parameters the request left out: the fields of the window of the answer
// that are parameters of the operation. Without them a later page would be read over a window of its own, or refused.
func (c call) chosen(answer any) []setting {
	root, _ := answer.(object)
	window, _ := root.get(fieldWindow).(object)
	var out []setting
	for _, m := range window {
		if value, ok := m.value.(string); ok && c.takes[m.key] && !c.query.Has(m.key) {
			out = append(out, setting{m.key, value})
		}
	}
	return out
}

// findPage looks for the closest object with a forward cursor and a list next to it. A cursor that leads to a next page
// with no list that can be told stops the search: its page has an empty list name.
func findPage(answer any) (page, bool) {
	type node struct {
		path  []string
		value object
	}
	root, ok := answer.(object)
	if !ok {
		return page{}, false
	}
	for queue := []node{{nil, root}}; len(queue) > 0; queue = queue[1:] {
		n := queue[0]
		for _, m := range n.value {
			if slices.Contains(forwardCursors, m.key) {
				if list, found := listField(n.value); found || m.value != nil {
					return page{path: n.path, list: list, cursor: m.key}, true
				}
			}
			if child, ok := m.value.(object); ok {
				queue = append(queue, node{append(slices.Clone(n.path), m.key), child})
			}
		}
	}
	return page{}, false
}

// listField is the list of a page: its items, or else its only array. Items that are not an array are no list.
func listField(o object) (string, bool) {
	var arrays []string
	for _, m := range o {
		_, isArray := m.value.([]any)
		if m.key == fieldItems {
			if !isArray {
				return "", false
			}
			return m.key, true
		}
		if isArray {
			arrays = append(arrays, m.key)
		}
	}
	if len(arrays) != 1 {
		return "", false
	}
	return arrays[0], true
}

// holder is the object of the answer that holds the list.
func (p page) holder(answer any) object {
	o, _ := answer.(object)
	for _, key := range p.path {
		o, _ = o.get(key).(object)
	}
	return o
}

func (p page) items(answer any) []any {
	items, _ := p.holder(answer).get(p.list).([]any)
	return items
}

// next is the value that asks for the next page and the parameter that takes it; false on the last page.
func (p page) next(answer any) (string, string, bool) {
	value := p.holder(answer).get(p.cursor)
	param := paramCursor
	if p.cursor == fieldNextOffset {
		param = paramOffset
	}
	switch v := value.(type) {
	case string:
		return param, v, true
	case json.Number:
		return param, v.String(), true
	}
	return param, "", false
}

// allPages completes the list of the first answer with the items of every page that follows it, and clears its forward
// cursor. The other lists stay as the first page has them. It is false when there was no page to follow.
func allPages(ctx context.Context, to server, c call, answer any) (bool, error) {
	p, ok := findPage(answer)
	if !ok {
		return false, nil
	}
	param, cursor, more := p.next(answer)
	if !more {
		return false, nil
	}
	if p.list == "" {
		return false, &failure{status: exitFailed, message: "there are more pages, but the answer of " + to.base +
			" does not say which of its lists they continue"}
	}
	items := p.items(answer)
	chosen := c.chosen(answer)
	c.query = maps.Clone(c.query)
	for _, s := range chosen {
		c.query.Set(s.param, s.value)
	}
	for seen := map[string]bool{c.query.Get(param): true}; more; {
		if seen[cursor] {
			return false, &failure{status: exitFailed, message: "the server gives the same " + param + " again: the pages would not end"}
		}
		seen[cursor] = true
		c.query.Set(param, cursor)
		following, err := to.page(ctx, c, p)
		if err != nil {
			return false, err
		}
		items = append(items, p.items(following)...)
		param, cursor, more = p.next(following)
	}
	holder := p.holder(answer)
	holder.set(p.list, items)
	holder.set(p.cursor, nil)
	return true, nil
}

// page asks for one more page, which must hold the same list as the first one.
func (s server) page(ctx context.Context, c call, p page) (any, error) {
	res, err := s.send(ctx, c)
	if err != nil {
		return nil, err
	}
	answer, err := decodeAnswer(res.body)
	if found, ok := findPage(answer); err != nil || !ok || found.list != p.list || !slices.Equal(found.path, p.path) {
		return nil, &failure{status: exitFailed, message: "a page that " + s.base + " answers does not have the list of the first one"}
	}
	return answer, nil
}
