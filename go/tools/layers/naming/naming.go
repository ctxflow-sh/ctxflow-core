// Package naming holds the word rules that the Go analyzer (tools/layers) and the SQL check (tools/quality) share.
package naming

import (
	"regexp"
	"strings"
	"unicode"
)

// CodeToken is a taxonomy code as a whole name segment: a letter among S, C, M, N followed by one or two digits.
var CodeToken = regexp.MustCompile(`^[SCMNscmn][0-9]{1,2}$`)

// SplitName splits an identifier into its words: on underscores and on lower-to-upper case changes. Digits stay with
// the word before them, so sha256 and s4 are one word each.
func SplitName(name string) []string {
	var words []string
	for part := range strings.SplitSeq(name, "_") {
		runes := []rune(part)
		start := 0
		for i := 1; i < len(runes); i++ {
			prev, cur := runes[i-1], runes[i]
			lowerToUpper := (unicode.IsLower(prev) || unicode.IsDigit(prev)) && unicode.IsUpper(cur)
			acronymEnd := unicode.IsUpper(prev) && unicode.IsUpper(cur) && i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if lowerToUpper || acronymEnd {
				words = append(words, string(runes[start:i]))
				start = i
			}
		}
		if start < len(runes) {
			words = append(words, string(runes[start:]))
		}
	}
	return words
}
