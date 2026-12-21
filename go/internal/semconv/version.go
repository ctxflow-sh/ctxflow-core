package semconv

import (
	_ "embed" // the synced registry metadata
	"fmt"
	"strings"
)

//go:embed VERSION
var versionFile string

// Version is the version of the ctxflow semantic conventions the package was synced to.
var Version = mustField("semconv")

// ContentHash is a digest of the synced registry with the version string left out: it changes when the attribute
// set changes, not when only the version number does. It is a short form of the `content` line of VERSION.
var ContentHash = mustHash(mustField("content"))

// field returns the value of a `key: value` line of VERSION.
func field(file, key string) (string, bool) {
	for line := range strings.SplitSeq(file, "\n") {
		if k, v, ok := strings.Cut(line, ": "); ok && k == key && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

func mustField(key string) string {
	v, ok := field(versionFile, key)
	if !ok {
		panic(fmt.Sprintf("semconv: VERSION has no %q line", key))
	}
	return v
}

// mustHash shortens a `sha256:<hex>` digest to its first 12 hex digits.
func mustHash(content string) string {
	hex, ok := strings.CutPrefix(content, "sha256:")
	if !ok || len(hex) < 12 {
		panic(fmt.Sprintf("semconv: VERSION content %q is not a sha256 digest", content))
	}
	return hex[:12]
}
