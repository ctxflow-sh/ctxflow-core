// Command migrationcheck fails when a new goose migration breaks the migration rules, or when a released one changed.
//
// Rules (each one can be waived with an annotation, see below):
//
//  1. `CREATE [UNIQUE] INDEX` on a big table (`evidence_event`, `span`, `span_*`, `end_user_trace`) must use CONCURRENTLY,
//     unless the table is created in the same file (it is empty then). A migration with CONCURRENTLY needs goose's
//     `-- +goose NO TRANSACTION` and may hold only index statements.
//  2. `DROP TABLE`, `ALTER TABLE ... DROP COLUMN` and `ALTER TABLE ... RENAME` need an annotation.
//  3. A top-level UPDATE, DELETE, TRUNCATE (or an upsert) on a ledger table (`evidence_event`, `evidence_chain_head`,
//     `evidence_chain_floor`, `span_rebuild_cursor`) needs an annotation. Statements inside `$$ ... $$` bodies and
//     GRANT/REVOKE privilege lists are not writes.
//  4. A migration listed in migrations.lock.json must keep its hash (the file without its whole-line comments, except the
//     goose directives). `-update` adds the hashes of the migrations the lock does not have yet and never rewrites an entry.
//
// Annotation: a SQL comment on its own line directly above the statement, with a mandatory reason:
//
//	-- migration-check: allow <non-concurrent-index|destructive|ledger-write> -- <reason>
//
// The migrations up to index 00001 (the baseline) are exempt from rules 1 to 3; the lock covers them.
//
// Usage, from go/: go run ./tools/migrationcheck [-dir migrations] [-lock migrations/migrations.lock.json] [-update]
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "migrationcheck:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("migrationcheck", flag.ContinueOnError)
	dir := flags.String("dir", "migrations", "directory of the goose migrations")
	lockPath := flags.String("lock", "migrations/migrations.lock.json", "the lock file of released migrations")
	update := flags.Bool("update", false, "add the migrations the lock does not have yet (never rewrites an entry)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	files, err := readMigrations(*dir)
	if err != nil {
		return err
	}
	lock, err := readLock(*lockPath, *update)
	if err != nil {
		return err
	}
	if *update {
		return writeLock(*lockPath, files, lock)
	}
	if problems := findMigrationProblems(files, lock); len(problems) > 0 {
		return fmt.Errorf("%s:\n  - %s", *dir, strings.Join(problems, "\n  - "))
	}
	fmt.Println("migrationcheck:", describeLock(files, lock))
	return nil
}

// readMigrations reads every `*.sql` file of dir, sorted by name.
func readMigrations(dir string) ([]migrationFile, error) {
	fsys := os.DirFS(dir)
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	files := make([]migrationFile, 0, len(names))
	for _, name := range names {
		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		files = append(files, migrationFile{name: name, sql: string(body)})
	}
	return files, nil
}

// readLock reads the lock file. A missing file is an empty lock only when it is about to be written.
func readLock(path string, creating bool) (lockFile, error) {
	body, err := fs.ReadFile(os.DirFS(filepath.Dir(path)), filepath.Base(path))
	if errors.Is(err, fs.ErrNotExist) && creating {
		return lockFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	var lock lockFile
	if err := json.Unmarshal(body, &lock); err != nil {
		return nil, fmt.Errorf("%s: not a map of tag to hash: %w", path, err)
	}
	return lock, nil
}

// writeLock adds the new migrations to the lock file, sorted by tag.
func writeLock(path string, files []migrationFile, lock lockFile) error {
	next := addToLock(files, lock)
	body, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, append(body, '\n'), 0o600); err != nil {
		return err
	}
	fmt.Printf("migrationcheck: lock has %d migrations (%d added)\n", len(next), len(next)-len(lock))
	return nil
}
