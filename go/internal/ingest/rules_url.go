package ingest

import (
	"strconv"
	"strings"

	whatwg "github.com/nationallibraryofnorway/whatwg-url/url"
)

// URL parts derived by the core: the ingest takes the full URL off the span (it is content, it may carry a query or
// credentials), so the parts that are safe to show are made here, before, and kept as standard attributes. Never the
// query, the fragment or the userinfo. The reference is server/ingest/url-parts.ts and `safeTarget` of
// shared/operation-access.ts; URLs are parsed as the WHATWG URL standard says, as `URL` does.

// jsTrim is String.prototype.trim.
func jsTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		switch r {
		case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
			return true
		}
		return r >= 0x2000 && r <= 0x200A
	})
}

// urlParts are the safe parts of an absolute URL. Port is only the explicit one ("" when none).
type urlParts struct {
	scheme string
	host   string
	port   string
	path   string
}

// parseURLParts is the parts of an absolute URL with a host; false for anything else (relative, malformed, no host).
func parseURLParts(text string) (urlParts, bool) {
	u, err := whatwg.Parse(jsTrim(text))
	if err != nil {
		return urlParts{}, false
	}
	// WHATWG keeps the brackets of an IPv6 host; `server.address` does not.
	host := strings.TrimSuffix(strings.TrimPrefix(u.Hostname(), "["), "]")
	if host == "" {
		return urlParts{}, false
	}
	path := u.Pathname()
	if path == "" {
		path = "/"
	}
	return urlParts{scheme: strings.TrimSuffix(u.Protocol(), ":"), host: host, port: u.Port(), path: path}, true
}

// urlSourceKeys are the content attributes the parts are taken from, in order of precedence (the stable key wins).
var urlSourceKeys = []string{"url.full", "http.url"}

// oldToNew maps old keys to the new one they stand for: sending the old one counts as sending the new one.
var oldToNew = map[string]string{"net.peer.name": "server.address", "net.peer.port": "server.port", "http.scheme": "url.scheme"}

func stringOf(list []KeyValue, key string) string {
	for _, a := range list {
		if a.Key == key {
			if a.Value != nil && a.Value.String != nil {
				return *a.Value.String
			}
			return ""
		}
	}
	return ""
}

func stringAttr(key, value string) KeyValue {
	return KeyValue{Key: key, Value: &AnyValue{String: &value}}
}

// derivedURLParts is the derived URL attributes of a span: from `url.full` (else `http.url`) among its content
// attributes, the parts the producer did not send among its kept ones. Nothing when the URL is missing or invalid. A
// producer value is never overwritten.
func derivedURLParts(content, kept []KeyValue) []KeyValue {
	var parts urlParts
	source := ""
	// The first source that parses: an invalid `url.full` does not hide a good `http.url`.
	for _, key := range urlSourceKeys {
		if p, ok := parseURLParts(stringOf(content, key)); ok {
			parts, source = p, key
			break
		}
	}
	if source == "" {
		return nil
	}
	sent := make(map[string]struct{}, len(kept))
	for _, a := range kept {
		if newKey, ok := oldToNew[a.Key]; ok {
			sent[newKey] = struct{}{}
		} else {
			sent[a.Key] = struct{}{}
		}
	}
	candidates := []KeyValue{stringAttr("url.scheme", parts.scheme), stringAttr("server.address", parts.host)}
	if parts.port != "" {
		port, err := strconv.ParseInt(parts.port, 10, 64)
		if err == nil {
			candidates = append(candidates, KeyValue{Key: "server.port", Value: &AnyValue{Int: bigInt(port)}})
		}
	}
	candidates = append(candidates, stringAttr("url.path", parts.path))
	var added []KeyValue
	for _, c := range candidates {
		if _, ok := sent[c.Key]; !ok {
			added = append(added, c)
		}
	}
	if len(added) == 0 {
		return nil
	}
	return append(added, stringAttr(derivedURLSourceKey, source))
}

// The kinds of key that hold a whole URL, a request target, a host, a query or a fragment.
var (
	// urlValueKeys hold a whole URL or a request target: userinfo, query and fragment go.
	urlValueKeys = map[string]struct{}{"url.full": {}, "url.original": {}, "http.url": {}, "http.target": {}, "url.path": {}}
	// urlQueryKeys are only a query string, or a fragment: nothing of them is kept.
	urlQueryKeys = map[string]struct{}{"url.query": {}, "url.fragment": {}}
	// urlHostKeys hold a host: a `user:pass@` prefix goes.
	urlHostKeys = map[string]struct{}{"server.address": {}, "net.peer.name": {}, "url.domain": {}}
)

// cutUserinfo cuts userinfo from a URI the parser rejects: everything after the scheme separator (`://`, or a leading
// `//`) up to the LAST `@` goes. It can cut more than the userinfo; it never leaves a password behind.
func cutUserinfo(text string) string {
	start := -1
	if sep := strings.Index(text, "://"); sep >= 0 {
		start = sep + 3
	} else if strings.HasPrefix(text, "//") {
		start = 2
	}
	if start < 0 {
		return text
	}
	rest := text[start:]
	return text[:start] + rest[strings.LastIndex(rest, "@")+1:]
}

// stripQuery is a target cut at the first `?` or `#`.
func stripQuery(target string) string {
	if cut := strings.IndexAny(target, "?#"); cut >= 0 {
		return target[:cut]
	}
	return target
}

// safeTarget is a URL or MCP resource without userinfo, query or fragment. Parsed as a URL when it can be (the
// `file:` and `postgres:` forms too); otherwise cut by hand at the last `@` of the authority.
func safeTarget(text string) string {
	trimmed := jsTrim(text)
	if u, err := whatwg.Parse(trimmed); err == nil && (u.Host() != "" || u.Scheme() == "file") {
		u.SetUsername("")
		u.SetPassword("")
		u.SetSearch("")
		u.SetHash("")
		return u.Href(false)
	}
	return stripQuery(cutUserinfo(trimmed))
}

// redactURLAttribute is the attribute with its URL secrets removed, or false when nothing of it may be kept: a bare
// query string or fragment, or a value of a URL key that is not a string (counted in tally). Other keys pass through
// unchanged.
func redactURLAttribute(a KeyValue, tally *Tally) (KeyValue, bool) {
	if _, drop := urlQueryKeys[a.Key]; drop {
		return KeyValue{}, false
	}
	_, isValue := urlValueKeys[a.Key]
	_, isHost := urlHostKeys[a.Key]
	if !isValue && !isHost {
		return a, true
	}
	if a.Value == nil || a.Value.String == nil {
		tally.Add(ReasonOverLimit, a.Key, 1)
		return KeyValue{}, false
	}
	safe := safeTarget(*a.Value.String)
	if !isValue {
		safe = safe[strings.LastIndex(safe, "@")+1:]
	}
	return stringAttr(a.Key, safe), true
}

// redactURLAttributes is redactURLAttribute over a list. Applied at ingest, before an attribute reaches the ledger
// or the text store.
func redactURLAttributes(list []KeyValue, tally *Tally) []KeyValue {
	out := make([]KeyValue, 0, len(list))
	for _, a := range list {
		if r, ok := redactURLAttribute(a, tally); ok {
			out = append(out, r)
		}
	}
	return out
}
