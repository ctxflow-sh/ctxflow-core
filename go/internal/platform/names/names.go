// Package names validates and slugs the names of projects and environments.
package names

import (
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// maxSlugLength is the longest slug.
const maxSlugLength = 48

// Issue is a VALIDATION error on the field "name", for a name that is empty or too long.
func Issue(message string) *apierr.Error {
	return apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{"name"}, Message: message}})
}

// Trim trims a name and checks its length: 1 to maxLen characters after trimming, as the contract schemas do. It counts UTF-16 code units (the length of a JavaScript string, which clients check), so a character outside the basic plane
// counts twice. The error is VALIDATION on the field "name".
func Trim(name string, maxLen int) (string, error) {
	name = strings.TrimSpace(name)
	switch n := wire.UTF16Len(name); {
	case n < 1:
		return "", Issue("expected length >= 1")
	case n > maxLen:
		return "", Issue("expected length <= " + strconv.Itoa(maxLen))
	}
	return name, nil
}

// Slug is the slug of a name; VALIDATION on the field "name" when nothing usable is left.
func Slug(name string) (string, error) {
	s := Make(name)
	if s == "" {
		return "", Issue("Invalid name")
	}
	return s, nil
}

// Make returns the lowercase, hyphen-separated, URL-safe slug of value, or "" when nothing is left. It does
// NFKD, no combining marks, lowercase, runs of other characters become one hyphen, at most 48
// characters.
func Make(value string) string {
	var b strings.Builder
	pendingHyphen := false
	for _, r := range norm.NFKD.String(value) {
		if r >= 0x300 && r <= 0x36f {
			continue
		}
		r = unicode.ToLower(r)
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if pendingHyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			pendingHyphen = false
			b.WriteRune(r)
			continue
		}
		pendingHyphen = true
	}
	out := b.String()
	if len(out) > maxSlugLength {
		out = out[:maxSlugLength] // it may end in a hyphen (slugs already stored are cut the same way)
	}
	return out
}
