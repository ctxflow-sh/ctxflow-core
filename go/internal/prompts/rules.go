package prompts

import (
	"crypto/rand"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// totalWeight is what the weights of the variants of a publication add up to.
const totalWeight = 100

// variable is `{{name}}`, with optional spaces or tabs inside the braces. Any other brace text is plain text.
var variable = regexp.MustCompile(`\{\{[ \t]*([A-Za-z_][A-Za-z0-9_]*)[ \t]*\}\}`)

// variables is the distinct names of the variables of a text, in order of first use.
func variables(text string) []string {
	out := []string{}
	for _, match := range variable.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(out, match[1]) {
			out = append(out, match[1])
		}
	}
	return out
}

// Variant is one version a publication serves and its share of the calls.
type Variant struct {
	Version int32
	Weight  int32
}

// invalidAt is VALIDATION on one field of the body.
func invalidAt(message, field string) error {
	return apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{field}, Message: message}})
}

// checkVariants is VALIDATION when a version is repeated or the weights do not add up to totalWeight.
func checkVariants(variants []Variant) error {
	seen := make(map[int32]bool, len(variants))
	sum := 0
	for _, v := range variants {
		if seen[v.Version] {
			return invalidAt("a version appears once", "variants")
		}
		seen[v.Version] = true
		sum += int(v.Weight)
	}
	if sum != totalWeight {
		return invalidAt("the weights must sum 100", "variants")
	}
	return nil
}

// storable reports whether the database can hold s: valid UTF-8 without U+0000.
func storable(s string) bool { return utf8.ValidString(s) && !strings.ContainsRune(s, 0) }

// checkStorable is VALIDATION on the field when the database cannot hold value.
func checkStorable(field, value string) error {
	if !storable(value) {
		return invalidAt("expected valid text without the NUL character", field)
	}
	return nil
}

// versionsOf is the versions of the variants, in ascending order.
func versionsOf(variants []Variant) []int32 {
	out := make([]int32, len(variants))
	for i, v := range variants {
		out[i] = v.Version
	}
	slices.Sort(out)
	return out
}

// seedFor is the seed of a publication of next: the one of the live publication when both serve the same versions, so
// that a change of weights moves as few callers as it can; else a new one. live is nil when nothing is published.
func seedFor(live *Rollout, next []Variant) string {
	if live != nil && slices.Equal(versionsOf(live.Variants), versionsOf(next)) {
		return live.Seed
	}
	return rand.Text()
}
