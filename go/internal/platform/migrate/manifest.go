package migrate

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Entry is one drizzle migration that the baseline contains.
type Entry struct {
	Tag  string `json:"tag"`
	When int64  `json:"when"`
	Hash string `json:"hash"`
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
		case !hasHash(rows, e.Hash):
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

func hasHash(rows []Applied, hash string) bool {
	for _, r := range rows {
		if r.Hash == hash {
			return true
		}
	}
	return false
}

// joinProblems formats a list of problems, one per line.
func joinProblems(problems []string) string {
	return "  - " + strings.Join(problems, "\n  - ")
}
