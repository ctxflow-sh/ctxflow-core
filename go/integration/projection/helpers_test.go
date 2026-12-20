//go:build integration

package projection

import (
	"cmp"
	"slices"
)

// sortBy sorts the items by the text key.
func sortBy[T any](items []T, key func(T) string) {
	slices.SortStableFunc(items, func(a, b T) int { return cmp.Compare(key(a), key(b)) })
}

// derefInt is the value of a number, or -1 when there is none.
func derefInt(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}
