package api

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
)

// listItems is the property that holds the list of an answer that has several arrays.
const listItems = "items"

// mustHaveTextFields panics when a declared field of the readable output is not in an item of the list the operation
// answers with, or, for a table, is one a cell cannot hold: the command line would show an empty column.
func (oc *opContext) mustHaveTextFields() {
	if len(oc.op.Text.Fields) == 0 {
		return
	}
	item := oc.api.answerItem(oc.doc, oc.op.SuccessStatus)
	if item == nil {
		panic(fmt.Sprintf("api: operation %q: it declares the fields of a list and answers with none", oc.op.ID))
	}
	for _, path := range oc.op.Text.Fields {
		at := item
		for name := range strings.SplitSeq(path, ".") {
			if at = oc.api.property(at, name); at == nil {
				panic(fmt.Sprintf("api: operation %q: field %q is not in the answer", oc.op.ID, path))
			}
		}
		if oc.op.Text.Layout == "" && oc.api.holdsObject(at) {
			panic(fmt.Sprintf("api: operation %q: field %q is an object, which a table cannot show", oc.op.ID, path))
		}
	}
}

// holdsObject is true for the schema of an object or of a list of objects, also as a branch of a union.
func (a *API) holdsObject(s *huma.Schema) bool {
	s = a.deref(s)
	if s == nil {
		return false
	}
	if s.Type == huma.TypeObject || a.holdsObject(s.Items) {
		return true
	}
	return slices.ContainsFunc(slices.Concat(s.OneOf, s.AnyOf, s.AllOf), a.holdsObject)
}

// answerItem is the schema of an item of the list of the successful answer: the answer itself when it is an array, else
// its items or its only array, as the command line reads it. Nil when there is no such list.
func (a *API) answerItem(doc *huma.Operation, status int) *huma.Schema {
	if status == 0 {
		status = http.StatusOK
	}
	response := doc.Responses[strconv.Itoa(status)]
	if response == nil || response.Content["application/json"] == nil {
		return nil
	}
	answer := a.deref(response.Content["application/json"].Schema)
	if answer == nil {
		return nil
	}
	if answer.Type == huma.TypeArray {
		return answer.Items
	}
	var arrays []*huma.Schema
	for _, name := range slices.Sorted(maps.Keys(answer.Properties)) {
		p := a.deref(answer.Properties[name])
		if p == nil || p.Type != huma.TypeArray {
			continue
		}
		if name == listItems {
			return p.Items
		}
		arrays = append(arrays, p)
	}
	if len(arrays) != 1 {
		return nil
	}
	return arrays[0].Items
}

// property is the schema of the field name of an object schema, or of a branch of its union; nil when there is none.
func (a *API) property(s *huma.Schema, name string) *huma.Schema {
	s = a.deref(s)
	if s == nil {
		return nil
	}
	if p, ok := s.Properties[name]; ok {
		return p
	}
	for _, branch := range slices.Concat(s.OneOf, s.AnyOf, s.AllOf) {
		if p := a.property(branch, name); p != nil {
			return p
		}
	}
	return nil
}
