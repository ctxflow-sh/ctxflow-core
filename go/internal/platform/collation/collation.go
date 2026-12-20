// Package collation orders text like JavaScript's localeCompare with the default locale.
package collation

import (
	"sync"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// collators holds one collator per concurrent caller: a collate.Collator keeps internal buffers and is not safe for
// concurrent use, so the requests of the server must not share one.
var collators = sync.Pool{New: func() any { return collate.New(language.Und) }}

// Compare orders two strings the way localeCompare does: negative, zero or positive.
func Compare(a, b string) int {
	c, ok := collators.Get().(*collate.Collator)
	if !ok {
		c = collate.New(language.Und)
	}
	defer collators.Put(c)
	return c.CompareString(a, b)
}
