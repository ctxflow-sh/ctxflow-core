package operationaccess

import (
	"regexp"
	"strings"

	whatwg "github.com/nationallibraryofnorway/whatwg-url/url"
)

// JSTrim is String.prototype.trim.
func JSTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		switch r {
		case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
			return true
		}
		return r >= 0x2000 && r <= 0x200A
	})
}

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

// SafeTarget is a URL or MCP resource without userinfo, query or fragment. Parsed as a URL when it can be (the
// `file:` and `postgres:` forms too); otherwise cut by hand at the last `@` of the authority.
func SafeTarget(text string) string {
	trimmed := JSTrim(text)
	if u, err := whatwg.Parse(trimmed); err == nil && (u.Host() != "" || u.Scheme() == "file") {
		u.SetUsername("")
		u.SetPassword("")
		u.SetSearch("")
		u.SetHash("")
		return u.Href(false)
	}
	return stripQuery(cutUserinfo(trimmed))
}

var (
	numericSegment = regexp.MustCompile(`^\d+$`)
	uuidSegment    = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	longHex        = regexp.MustCompile(`(?i)^[0-9a-f]{16,}$`)
	base64URL      = regexp.MustCompile(`^[A-Za-z0-9_-]{20,}$`)
	slugIDPiece    = regexp.MustCompile(`^[a-z0-9]{16,}$`)
	hasDigit       = regexp.MustCompile(`\d`)
	hasLetter      = regexp.MustCompile(`[A-Za-z]`)
	hasLower       = regexp.MustCompile(`[a-z]`)
	hasSeparator   = regexp.MustCompile(`[-_]`)
)

// isIDSegment is true for a path segment that looks like an id.
func isIDSegment(segment string) bool {
	if numericSegment.MatchString(segment) || uuidSegment.MatchString(segment) || longHex.MatchString(segment) {
		return true
	}
	// A base64url id mixes letters and digits. A lowercase slug with separators (`release-notes-2024-q1-final`,
	// `john_doe_1990`) is a name, unless one of its pieces is itself a long id (TypeID `user_01h455vb4pex5vsknk084sn02q`).
	if !base64URL.MatchString(segment) || !hasDigit.MatchString(segment) || !hasLetter.MatchString(segment) {
		return false
	}
	if !hasSeparator.MatchString(segment) || segment != strings.ToLower(segment) {
		return true
	}
	for _, piece := range hasSeparator.Split(segment, -1) {
		if slugIDPiece.MatchString(piece) && hasDigit.MatchString(piece) && hasLower.MatchString(piece) {
			return true
		}
	}
	return false
}

// DeriveTemplate is the route template of a real path: numeric, UUID, long hex and base64url segments become `{id}`.
// A lowercase slug with `-` or `_` separators stays as it is unless a piece is a long id.
func DeriveTemplate(path string) string {
	segments := strings.Split(path, "/")
	for i, s := range segments {
		if isIDSegment(s) {
			segments[i] = "{id}"
		}
	}
	return strings.Join(segments, "/")
}
