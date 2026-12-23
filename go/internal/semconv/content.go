package semconv

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// Kind says what the ingest gate does with a content key.
type Kind string

// The kinds of content key. The empty Kind is "not content".
const (
	// Drop takes the attribute off the span.
	Drop Kind = "drop"
	// Filter keeps only the allow-listed scalar members of the value.
	Filter Kind = "filter"
	// None is a key that carries no content.
	None Kind = ""
)

type matcher struct {
	re   *regexp.Regexp
	kind Kind
	// head is the literal first segment of the pattern; empty when it starts with `*`.
	head string
}

type matchers struct {
	byHead   map[string][]matcher
	wildcard []matcher
	maxSegs  int
}

// patternRegexp is the regexp of a content pattern: `*` is one segment, and the key or any sub-key of it matches.
func patternRegexp(pattern string) *regexp.Regexp {
	segments := strings.Split(pattern, ".")
	parts := make([]string, len(segments))
	for i, s := range segments {
		if s == "*" {
			parts[i] = `[^.]+`
		} else {
			parts[i] = regexp.QuoteMeta(s)
		}
	}
	// JavaScript's `.` does not match a line terminator: the tail of the pattern does not either.
	return regexp.MustCompile(`^` + strings.Join(parts, `\.`) + "(?:\\.[^\n\r\u2028\u2029]+)?$")
}

var contentMatchers = sync.OnceValue(func() *matchers {
	m := &matchers{byHead: map[string][]matcher{}}
	for _, c := range contentPatterns {
		head, _, _ := strings.Cut(c.pattern, ".")
		mt := matcher{re: patternRegexp(c.pattern), kind: c.kind, head: head}
		if head == "*" {
			mt.head = ""
			m.wildcard = append(m.wildcard, mt)
		} else {
			m.byHead[head] = append(m.byHead[head], mt)
		}
		m.maxSegs = max(m.maxSegs, strings.Count(c.pattern, ".")+1)
	}
	return m
})

func kindOf(ms []matcher, key string) Kind {
	kind := None
	for _, m := range ms {
		if !m.re.MatchString(key) {
			continue
		}
		if m.kind == Drop {
			return Drop
		}
		kind = Filter
	}
	return kind
}

// ContentKindFrom is the content kind of the keys from `from` on, joined with dots. Only the matchers whose first
// segment is the first segment of the path are tried, and only on the first keys: a pattern matches on its own
// segments and what follows them, so keys past the longest pattern cannot change the answer. keys are normalized
// (NFKC, lower case) by the caller.
func ContentKindFrom(keys []string, from int) Kind {
	ms := contentMatchers()
	first := keys[from]
	head, _, _ := strings.Cut(first, ".")
	byHead := ms.byHead[head]
	if byHead == nil && len(ms.wildcard) == 0 {
		return None
	}
	end := min(len(keys), from+ms.maxSegs+2)
	path := strings.Join(keys[from:end], ".")
	kind := kindOf(byHead, path)
	if kind == Drop {
		return kind
	}
	if wild := kindOf(ms.wildcard, path); wild != None {
		return wild
	}
	return kind
}

// contentExceptions are the exact attribute paths (normalized, dot-joined) that a broader content pattern would catch
// but that carry no content: the span-attribute sources of the compat rows whose target is an identifier
// (`ctxflow.end_user.id`, `ctxflow.conversation.id`). They come from the compatibility table, so a dialect that names
// its identifier under a path the content patterns match needs no second list. A sub-key of an exception is not one.
var contentExceptions = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for _, target := range []string{EndUserID, ConversationID} {
		for _, source := range identifierSources(target) {
			out[NormalizeKey(source)] = true
		}
	}
	return out
})

// IsContentException reports whether the whole key path (normalized by the caller) is an exception to the content
// patterns: the attribute carries no content, whatever pattern its path or a suffix of it would match.
func IsContentException(keys []string) bool {
	return contentExceptions()[strings.Join(keys, ".")]
}

// FilterAllowedKey reports whether a member of a filter value may be kept.
func FilterAllowedKey(key string) bool {
	return slices.Contains(filterAllowedKeys, key)
}

// IsGatedKey reports whether the project keeps the attribute only when it stores text.
func IsGatedKey(key string) bool {
	return slices.Contains(gatedKeys, key)
}

// EndUserKeys is the set of span attributes that name the end user: `ctxflow.end_user.id` and the source of every
// compat row that gives it from a span attribute. It is derived from the compatibility table, the only place that
// knows a dialect, and sorted. The result is a copy.
//
// A key is only ever added, never removed: the sealed ledger keeps the old traces under the key the client sent, and
// the search and the erasure need it to find them.
func EndUserKeys() []string {
	return slices.Clone(endUserKeys())
}

var endUserKeys = sync.OnceValue(func() []string {
	keys := append([]string{EndUserID}, identifierSources(EndUserID)...)
	slices.Sort(keys)
	return slices.Compact(keys)
})

// identifierSources are the span attributes that the compat rows of an identifier target read. The lookup of the end
// user and the content exceptions use the raw key, so a row must give the value as it is: a row with a condition, a
// transform other than copy or a source outside the span attributes would make the raw key disagree with the value the
// API shows. Such a row is a table error, found at start.
func identifierSources(target string) []string {
	var out []string
	for _, t := range CompatTargets() {
		if t.Target != target {
			continue
		}
		for _, row := range t.Rows {
			if len(row.When) > 0 || row.From != "" || (row.Transform != nil && row.Transform.Kind != "copy") {
				panic(fmt.Sprintf("semconv: compat row %q (%s) to %s must be a plain copy of a span attribute", row.Source, row.Dialect, target))
			}
			out = append(out, row.Source)
		}
	}
	return out
}
