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

// metadataSpaces are the content patterns (drop or filter) that a compat identifier may sit under: a metadata space the client
// fills with ids and labels, not with content. Reviewed by hand: an identifier under any other content pattern fails
// Validate, so a new compat row cannot bypass a Drop.
var metadataSpaces = []string{"ai.telemetry.metadata.", "traceloop.association.properties."}

// derived is what the compatibility table gives to the content gate and to the end-user lookup.
type derived struct {
	endUserKeys []string
	exceptions  map[string]bool
	err         error
}

var derive = sync.OnceValue(func() derived {
	var d derived
	endUser, err := identifierSources(EndUserID)
	if err != nil {
		d.err = err
		return d
	}
	conversation, err := identifierSources(ConversationID)
	if err != nil {
		d.err = err
		return d
	}
	d.endUserKeys = slices.Compact(slices.Sorted(slices.Values(append([]string{EndUserID}, endUser...))))
	d.exceptions = map[string]bool{}
	for _, source := range slices.Concat(endUser, conversation) {
		normalized := NormalizeKey(source)
		if ContentKindFrom([]string{normalized}, 0) != None && !slices.ContainsFunc(metadataSpaces, func(p string) bool { return strings.HasPrefix(normalized, p) }) {
			d.err = fmt.Errorf("semconv: compat source %q is an identifier under a content pattern (drop or filter) outside the reviewed metadata spaces", source)
			return d
		}
		d.exceptions[source] = true
	}
	return d
})

// Validate checks what the compatibility table gives to the content gate and the end-user lookup. The server calls it at
// start: a bad table stops the start, never an ingest request.
func Validate() error { return derive().err }

// IsContentException reports whether an attribute is an exception to the content patterns: a top-level attribute whose
// key, as the client sent it, is exactly the source of a compat row that gives an identifier. A case variant, a
// nested path or a sub-key is not an exception: no compat row maps it, so the lookup would never find the id.
func IsContentException(rawKeys []string) bool {
	return len(rawKeys) == 1 && derive().exceptions[rawKeys[0]]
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
// knows a dialect, and sorted. The result is a copy. It panics on a table that Validate refuses; the server has
// stopped by then.
//
// A key is only ever added, never removed: the sealed ledger keeps the old traces under the key the client sent, and
// the search and the erasure need it to find them.
func EndUserKeys() []string {
	d := derive()
	if d.err != nil {
		panic(d.err)
	}
	return slices.Clone(d.endUserKeys)
}

// identifierSources are the span attributes that the compat rows of an identifier target read. The lookup of the end
// user and the content exceptions use the raw key, so a row must give the value as it is: a row with a condition, a
// transform other than copy or a source outside the span attributes would make the raw key disagree with the value the
// API shows. Such a row is a table error that Validate reports.
func identifierSources(target string) ([]string, error) {
	var out []string
	for _, t := range CompatTargets() {
		if t.Target != target {
			continue
		}
		for _, row := range t.Rows {
			if len(row.When) > 0 || row.From != "" || (row.Transform != nil && row.Transform.Kind != "copy") {
				return nil, fmt.Errorf("semconv: compat row %q (%s) to %s must be a plain copy of a span attribute", row.Source, row.Dialect, target)
			}
			out = append(out, row.Source)
		}
	}
	return out, nil
}
