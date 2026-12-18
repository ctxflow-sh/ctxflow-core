package semconv

import (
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
	return regexp.MustCompile(`^` + strings.Join(parts, `\.`) + "(?:\\.[^\n\r  ]+)?$")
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

// ContentKind is the content kind of a key: drop when a drop pattern of any dialect matches, else filter, else None.
func ContentKind(key string) Kind {
	ms := contentMatchers()
	all := make([]matcher, 0, len(contentPatterns))
	for _, list := range ms.byHead {
		all = append(all, list...)
	}
	all = append(all, ms.wildcard...)
	return kindOf(all, key)
}

// FilterAllowedKey reports whether a member of a filter value may be kept.
func FilterAllowedKey(key string) bool {
	return slices.Contains(filterAllowedKeys, key)
}

// IsGatedKey reports whether the project keeps the attribute only when it stores text.
func IsGatedKey(key string) bool {
	return slices.Contains(gatedKeys, key)
}

// EndUserKeys is the set of attributes that name the end user: `ctxflow.end_user.id` and every compat source of it.
func EndUserKeys() []string {
	return slices.Clone(endUserKeyList)
}
