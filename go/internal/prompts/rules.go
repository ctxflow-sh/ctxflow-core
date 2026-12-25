package prompts

import (
	"crypto/rand"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/pagecursor"
)

// totalWeight is what the weights of the variants of a publication add up to.
const totalWeight = 100

// variable is `{{name}}`, with optional spaces or tabs inside the braces. Any other brace text is plain text.
var variable = regexp.MustCompile(`\{\{[ \t]*([A-Za-z_][A-Za-z0-9_]*)[ \t]*\}\}`)

// promptName is the format of the name of a prompt, the same as the pattern of the create body.
var promptName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)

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

// matchesTag reports whether an If-None-Match header names tag: `*`, or a list with it. The comparison is the weak one
// HTTP asks for here, so the `W/` form that a proxy may make of the tag matches too.
func matchesTag(header []string, tag string) bool {
	for candidate := range strings.SplitSeq(strings.Join(header, ","), ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || strings.TrimPrefix(candidate, "W/") == tag {
			return true
		}
	}
	return false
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

// textField is a text of a request body and its name there.
type textField struct{ name, value string }

// checkStorable is VALIDATION on the first field whose text the database cannot hold.
func checkStorable(fields ...textField) error {
	for _, f := range fields {
		if !storable(f.value) {
			return invalidAt("expected valid text without the NUL character", f.name)
		}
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

// endOfTime is later than every publication: where the first page of them starts.
var endOfTime = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

// versionPosition is where a page of the versions of a prompt ends.
type versionPosition struct {
	Prompt  string `json:"p"`
	Version int32  `json:"n"`
}

func versionCursor(v PromptVersion) string {
	return pagecursor.Encode(versionPosition{Prompt: v.PromptID, Version: v.Version})
}

// versionsBefore is the number the versions of a page are below: every version without a cursor.
func versionsBefore(promptID, cursor string) (int32, error) {
	at, err := pagecursor.Decode(cursor, versionPosition{Version: math.MaxInt32},
		func(p versionPosition) bool { return p.Prompt == promptID && p.Version > 0 })
	return at.Version, err
}

// rolloutPosition is where a page of the publications of a prompt in an environment ends.
type rolloutPosition struct {
	Prompt      string    `json:"p"`
	Environment string    `json:"e"`
	At          time.Time `json:"a"`
}

func rolloutCursor(where Publication, last Rollout) string {
	return pagecursor.Encode(rolloutPosition{Prompt: where.PromptID, Environment: where.EnvironmentID, At: last.CreatedAt})
}

// rolloutsBefore is the time the publications of a page were made before.
func rolloutsBefore(where Publication, cursor string) (time.Time, error) {
	at, err := pagecursor.Decode(cursor, rolloutPosition{At: endOfTime}, func(p rolloutPosition) bool {
		return p.Prompt == where.PromptID && p.Environment == where.EnvironmentID && !p.At.IsZero()
	})
	return at.At, err
}
