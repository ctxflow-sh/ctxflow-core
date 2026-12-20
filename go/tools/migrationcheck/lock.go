package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// lastGrandfathered is the highest migration index that predates the rules. The baseline (00001) holds the schema as of the
// first release and is exempt from the rules, but the lock still covers it.
const lastGrandfathered = 1

var indexRE = regexp.MustCompile(`^(\d+)_`)

// migrationFile is one migration: its file name (`00002_name.sql`) and its SQL text.
type migrationFile struct{ name, sql string }

// lockFile maps the tag of a released migration (its file name without `.sql`) to its hash.
type lockFile map[string]string

// hashMigration hashes a migration without its whole-line SQL comments, so editing a comment is free. The goose directives
// (`-- +goose ...`) are comments too, but they change how the file runs, so they stay in the hash. CRLF is read as LF.
func hashMigration(sql string) string {
	var kept []string
	for l := range strings.SplitSeq(strings.ReplaceAll(sql, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(l)
		if !strings.HasPrefix(t, "--") || strings.HasPrefix(t, "-- +goose") {
			kept = append(kept, l)
		}
	}
	sum := sha256.Sum256([]byte(strings.Join(kept, "\n")))
	return hex.EncodeToString(sum[:])
}

func tagOf(name string) string { return strings.TrimSuffix(name, ".sql") }

// migrationIndex returns the index of a migration file name (`00102_x.sql` gives 102).
func migrationIndex(name string) (int, bool) {
	m := indexRE.FindStringSubmatch(name)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil
}

// findLockProblems reports a locked migration that changed or disappeared.
func findLockProblems(files []migrationFile, lock lockFile) []string {
	byTag := map[string]string{}
	for _, f := range files {
		byTag[tagOf(f.name)] = f.sql
	}
	var problems []string
	for _, tag := range slices.Sorted(maps.Keys(lock)) {
		sql, ok := byTag[tag]
		switch {
		case !ok:
			problems = append(problems, tag+": locked migration is missing.")
		case hashMigration(sql) != lock[tag]:
			problems = append(problems, tag+": a released migration changed (its hash differs from migrations.lock.json). Write a new migration instead.")
		}
	}
	return problems
}

// findMigrationProblems returns one message per problem found in the migrations; empty when they follow the rules. No file IO.
func findMigrationProblems(files []migrationFile, lock lockFile) []string {
	problems := findLockProblems(files, lock)
	for _, f := range files {
		if idx, ok := migrationIndex(f.name); ok && idx > lastGrandfathered {
			problems = append(problems, findRuleProblems(f.name, f.sql)...)
		}
	}
	return problems
}

// addToLock returns the lock extended with the migrations it does not have yet. An existing entry is never rewritten.
func addToLock(files []migrationFile, lock lockFile) lockFile {
	next := maps.Clone(lock)
	if next == nil {
		next = lockFile{}
	}
	for _, f := range files {
		if _, ok := next[tagOf(f.name)]; !ok {
			next[tagOf(f.name)] = hashMigration(f.sql)
		}
	}
	return next
}

// describeLock is the summary line printed on success.
func describeLock(files []migrationFile, lock lockFile) string {
	return fmt.Sprintf("%d migrations, %d locked, rules ok above %05d", len(files), len(lock), lastGrandfathered)
}
