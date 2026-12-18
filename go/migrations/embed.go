// Package migrations embeds the goose migrations of the core.
package migrations

import (
	"embed"
	"io/fs"
)

//go:embed *.sql
var files embed.FS

// FS returns the goose migrations (flat, named NNNNN_name.sql).
func FS() fs.FS { return files }
