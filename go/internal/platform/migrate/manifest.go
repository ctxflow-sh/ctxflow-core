package migrate

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
)

// Entry is one drizzle migration that the goose migrations contain.
type Entry struct {
	Tag  string `json:"tag"`
	When int64  `json:"when"`
	// Hash is the sha256 of the source file.
	Hash string `json:"hash"`
	// StrippedHash is the sha256 of the file after the release image dropped its whole-line SQL comments before it
	// hashed and applied it (`sed` of the Dockerfile): the hash a database migrated by a released image holds.
	StrippedHash string `json:"stripped_hash"`
	// Goose is the goose version whose file first contains this migration.
	Goose int64 `json:"goose"`
}

// Applied is one row of drizzle.__drizzle_migrations.
type Applied struct {
	Hash      string
	CreatedAt int64
}

// parseManifest decodes the embedded manifest.
func parseManifest(data []byte) ([]Entry, error) {
	var entries []Entry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("parse drizzle manifest: %w", err)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("parse drizzle manifest: no entries")
	}
	return entries, nil
}

// versionsUpTo is the sorted goose versions of the manifest that are at most v.
func versionsUpTo(manifest []Entry, v int64) []int64 {
	seen := map[int64]bool{}
	var out []int64
	for _, e := range manifest {
		if e.Goose <= v && !seen[e.Goose] {
			seen[e.Goose] = true
			out = append(out, e.Goose)
		}
	}
	slices.Sort(out)
	return out
}

// upTo is the manifest entries that goose versions up to v contain.
func upTo(manifest []Entry, v int64) []Entry {
	var out []Entry
	for _, e := range manifest {
		if e.Goose <= v {
			out = append(out, e)
		}
	}
	return out
}

// target is the goose version that matches a drizzle database: the lowest version whose migrations reach the last
// one the database applied (the highest when it is ahead of all). compare then tells whether it matches exactly.
func target(manifest []Entry, applied []Applied) int64 {
	var newest int64
	for _, a := range applied {
		newest = max(newest, a.CreatedAt)
	}
	versions := versionsUpTo(manifest, math.MaxInt64)
	for _, v := range versions {
		var last int64
		for _, e := range upTo(manifest, v) {
			last = max(last, e.When)
		}
		if last >= newest {
			return v
		}
	}
	return versions[len(versions)-1]
}

// compare lists what differs between the manifest and the drizzle bookkeeping: migrations that are missing (the
// database is behind), changed (same created_at, other hash: tampered or edited) and unknown (the database is ahead).
// An empty result means the database holds exactly the migrations of the baseline.
func compare(manifest []Entry, applied []Applied) []string {
	byWhen := make(map[int64][]Applied, len(applied))
	for _, a := range applied {
		byWhen[a.CreatedAt] = append(byWhen[a.CreatedAt], a)
	}
	var problems []string
	for _, e := range manifest {
		rows := byWhen[e.When]
		switch {
		case len(rows) == 0:
			problems = append(problems, fmt.Sprintf("missing: %s (created_at %d, hash %s): the database is behind", e.Tag, e.When, e.Hash))
		case !hasHash(rows, e):
			problems = append(problems, fmt.Sprintf("changed: %s (created_at %d): expected hash %s, found %s", e.Tag, e.When, e.Hash, rows[0].Hash))
		}
	}
	problems = append(problems, unknown(manifest, applied)...)
	return problems
}

// unknown lists the applied drizzle migrations that the manifest does not contain (the database is ahead).
func unknown(manifest []Entry, applied []Applied) []string {
	known := make(map[int64]bool, len(manifest))
	for _, e := range manifest {
		known[e.When] = true
	}
	var out []string
	for _, a := range applied {
		if !known[a.CreatedAt] {
			out = append(out, fmt.Sprintf("unknown: created_at %d, hash %s: the database is ahead of this build", a.CreatedAt, a.Hash))
		}
	}
	return out
}

// hasHash is true when a row holds the source hash or the stripped hash of e.
func hasHash(rows []Applied, e Entry) bool {
	for _, r := range rows {
		if r.Hash == e.Hash || r.Hash == e.StrippedHash {
			return true
		}
	}
	return false
}

// joinProblems formats a list of problems, one per line.
func joinProblems(problems []string) string {
	return "  - " + strings.Join(problems, "\n  - ")
}
