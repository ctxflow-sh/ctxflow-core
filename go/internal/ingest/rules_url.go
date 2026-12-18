package ingest

import (
	"strconv"
	"strings"

	whatwg "github.com/nationallibraryofnorway/whatwg-url/url"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/operationaccess"
)

// URL parts derived by the core: the ingest takes the full URL off the span (it is content, it may carry a query or
// credentials), so the parts that are safe to show are made here, before, and kept as standard attributes. Never the
// query, the fragment or the userinfo. The reference is server/ingest/url-parts.ts and `safeTarget` of
// shared/operation-access.ts; URLs are parsed as the WHATWG URL standard says, as `URL` does.

// urlParts are the safe parts of an absolute URL. Port is only the explicit one ("" when none).
type urlParts struct {
	scheme string
	host   string
	port   string
	path   string
}

// parseURLParts is the parts of an absolute URL with a host; false for anything else (relative, malformed, no host).
func parseURLParts(text string) (urlParts, bool) {
	u, err := whatwg.Parse(operationaccess.JSTrim(text))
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
	safe := operationaccess.SafeTarget(*a.Value.String)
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
