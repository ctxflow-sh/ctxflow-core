// Package pagecursor writes and reads the opaque cursor of a paged list: the position after a page, as base64url JSON.
package pagecursor

import (
	"encoding/base64"
	"encoding/json"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// Encode is the cursor of a position. A position holds plain values, which always marshal.
func Encode[P any](position P) string {
	raw, err := json.Marshal(position)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// Decode reads a cursor; "" is start, the position of the first page. accepts says whether the position is one of the
// list that is being read; a cursor that does not parse or that it refuses is VALIDATION on `cursor`.
func Decode[P any](cursor string, start P, accepts func(P) bool) (P, error) {
	if cursor == "" {
		return start, nil
	}
	var position, zero P
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || json.Unmarshal(raw, &position) != nil || !accepts(position) {
		return zero, apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{"cursor"}, Message: "invalid cursor"}})
	}
	return position, nil
}

// Request is the page a caller asks for: what follows Cursor ("" is the start of the list), at most Limit items.
type Request struct {
	Cursor string
	Limit  int
}

// Page is one page of a list. Next is the cursor of the following one, nil on the last page.
type Page[T any] struct {
	Items []T
	Next  *string
}

// Cut makes a page of at most limit items out of rows read with a limit one higher; position gives the cursor that
// follows an item.
func Cut[T any](rows []T, limit int, position func(T) string) Page[T] {
	if len(rows) <= limit {
		return Page[T]{Items: rows}
	}
	next := position(rows[limit-1])
	return Page[T]{Items: rows[:limit], Next: &next}
}
