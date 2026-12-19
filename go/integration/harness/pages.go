package harness

import (
	"net/url"
	"testing"
)

// page is the envelope of a paged list: the items and the cursor of the next page (null on the last one).
type page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

// Paged GETs a paged list as cred and returns every item, following nextCursor. path already holds a query string
// (for example the Window and a limit); each page is checked against go/openapi.json.
func Paged[T any](t testing.TB, s *Server, cred Credential, path string) []T {
	t.Helper()
	var items []T
	next := path
	for next != "" {
		p := OK[page[T]](t, Get(t, s, cred, next))
		items = append(items, p.Items...)
		next = ""
		if p.NextCursor != nil {
			next = path + "&cursor=" + url.QueryEscape(*p.NextCursor)
		}
	}
	return items
}
