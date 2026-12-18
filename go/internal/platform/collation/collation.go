// Package collation orders text like JavaScript's localeCompare with the default locale.
package collation

import (
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

var collator = collate.New(language.Und)

// Compare orders two strings the way localeCompare does: negative, zero or positive.
func Compare(a, b string) int { return collator.CompareString(a, b) }
