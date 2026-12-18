// Package migrations embeds the goose migrations of the core and the manifest of the drizzle migrations that the
// baseline replaces.
package migrations

import (
	"embed"
	"io/fs"
)

// BaselineVersion is the goose version of the baseline: the schema after the drizzle migration 0101 (the 0.6.0 state).
const BaselineVersion int64 = 1

//go:embed *.sql drizzle_manifest.json
var files embed.FS

// FS returns the goose migrations (flat, named NNNNN_name.sql).
func FS() fs.FS { return files }

// Manifest returns the JSON manifest of the drizzle migrations contained in the baseline: tag, journal "when" and
// the hashes and the goose version of each, in order.
func Manifest() ([]byte, error) { return files.ReadFile("drizzle_manifest.json") }
