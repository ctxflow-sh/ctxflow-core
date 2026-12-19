package harness

import (
	"net/url"
	"testing"
)

// maxPages bounds a walk through a paged list: a server that never ends the list fails the test.
const maxPages = 1000

// Page is the envelope of a paged list: the items and the cursor of the next page (null on the last one).
type Page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

// Pages GETs a paged list as cred and returns every page in order, following nextCursor; use it when the test asserts
// the pages themselves (their number or their size), and Paged when only the items matter. path already holds a query
// string (for example the Window and a limit); each page is checked against go/openapi.json.
func Pages[T any](t testing.TB, s *Server, cred Credential, path string) []Page[T] {
	t.Helper()
	var pages []Page[T]
	next := path
	for next != "" {
		if len(pages) == maxPages {
			t.Fatalf("GET %s: the list goes on after %d pages", path, maxPages)
		}
		p := OK[Page[T]](t, Get(t, s, cred, next))
		pages = append(pages, p)
		next = ""
		if p.NextCursor != nil {
			next = path + "&cursor=" + url.QueryEscape(*p.NextCursor)
		}
	}
	return pages
}

// Paged is Pages flattened: every item of the list, in order.
func Paged[T any](t testing.TB, s *Server, cred Credential, path string) []T {
	t.Helper()
	var items []T
	for _, p := range Pages[T](t, s, cred, path) {
		items = append(items, p.Items...)
	}
	return items
}
