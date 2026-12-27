// Package textx makes text fit to be stored.
package textx

import (
	"strings"
	"unicode/utf8"
)

// Storable is s as a text column takes it: valid UTF-8 with no NUL, cut between two characters to at most maxBytes.
func Storable(s string, maxBytes int) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
