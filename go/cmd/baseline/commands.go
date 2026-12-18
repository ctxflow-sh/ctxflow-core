package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/migrate"
)

type journal struct {
	Entries []struct {
		Tag  string `json:"tag"`
		When int64  `json:"when"`
	} `json:"entries"`
}

// manifest builds the drizzle manifest (tag, when, sha256 of each file as scripts/db-migrate.ts computes it) and
// returns it with the tag of the last migration.
func manifest(repo string) ([]byte, string, error) {
	root, err := os.OpenRoot(filepath.Join(repo, "server", "db", "migrations"))
	if err != nil {
		return nil, "", fmt.Errorf("open the drizzle migrations: %w", err)
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile("meta/_journal.json")
	if err != nil {
		return nil, "", fmt.Errorf("read the drizzle journal: %w", err)
	}
	var j journal
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, "", fmt.Errorf("parse the drizzle journal: %w", err)
	}
	entries := make([]migrate.Entry, 0, len(j.Entries))
	for _, e := range j.Entries {
		sql, err := root.ReadFile(e.Tag + ".sql")
		if err != nil {
			return nil, "", fmt.Errorf("read migration %s: %w", e.Tag, err)
		}
		sum := sha256.Sum256(sql)
		entries = append(entries, migrate.Entry{Tag: e.Tag, When: e.When, Hash: hex.EncodeToString(sum[:])})
	}
	if len(entries) == 0 {
		return nil, "", fmt.Errorf("the drizzle journal has no entries")
	}
	out, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return nil, "", err
	}
	return append(out, '\n'), entries[len(entries)-1].Tag, nil
}

// drizzleDatabase creates a scratch database migrated by the drizzle migrator (scripts/db-migrate.ts).
func drizzleDatabase(ctx context.Context, cfg config, admin *sql.DB, label string) (*scratch, error) {
	s, err := newScratch(ctx, cfg, admin, label)
	if err != nil {
		return s, err
	}
	cmd := exec.CommandContext(ctx, "node", "scripts/db-migrate.ts")
	cmd.Dir = cfg.repo
	cmd.Env = append(os.Environ(), "CTXFLOW_DATABASE_MIGRATION_URL="+s.ownerURL())
	if _, err := output(cmd); err != nil {
		return s, fmt.Errorf("scripts/db-migrate.ts: %w", err)
	}
	return s, nil
}

func openAdmin(cfg config) (*sql.DB, error) {
	return sql.Open("pgx", cfg.adminURL)
}

func generate(ctx context.Context, cfg config) error {
	admin, err := openAdmin(cfg)
	if err != nil {
		return err
	}
	defer func() { _ = admin.Close() }()
	man, last, err := manifest(cfg.repo)
	if err != nil {
		return err
	}
	drizzle, err := drizzleDatabase(ctx, cfg, admin, "drizzle")
	if drizzle != nil {
		defer drizzle.drop()
	}
	if err != nil {
		return err
	}
	dump, err := drizzle.dump(ctx, false)
	if err != nil {
		return err
	}
	text := baselineText(dump, last)
	out, err := os.OpenRoot("migrations")
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()
	if err := out.WriteFile(baselineFile, []byte(text), 0o600); err != nil {
		return err
	}
	if err := out.WriteFile(manifestFile, man, 0o600); err != nil {
		return err
	}
	fmt.Printf("baseline: wrote migrations/%s (%d bytes, up to %s) and migrations/%s\n", baselineFile, len(text), last, manifestFile)
	return nil
}

// differ collects the failed comparisons of check.
type differ struct{ failed int }

// same prints a line diff and counts a failure when want and got differ.
func (d *differ) same(what, want, got string) {
	if want == got {
		fmt.Printf("ok: %s\n", what)
		return
	}
	d.failed++
	fmt.Printf("FAIL: %s differs (- expected, + actual):\n%s\n", what, lineDiff(want, got))
}

// lineDiff lists the lines that differ, after the common head and tail, from a longest common subsequence.
func lineDiff(want, got string) string {
	a, b := trimCommon(strings.Split(want, "\n"), strings.Split(got, "\n"))
	lcs := lcsTable(a, b)
	var out strings.Builder
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			i, j = i+1, j+1
		case j == len(b) || (i < len(a) && lcs[i+1][j] >= lcs[i][j+1]):
			out.WriteString("- " + a[i] + "\n")
			i++
		default:
			out.WriteString("+ " + b[j] + "\n")
			j++
		}
	}
	return out.String()
}

// trimCommon drops the lines that both sides share at the start and at the end.
func trimCommon(a, b []string) ([]string, []string) {
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	return a, b
}

// lcsTable[i][j] is the length of the longest common subsequence of a[i:] and b[j:].
func lcsTable(a, b []string) [][]int32 {
	lcs := make([][]int32, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int32, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	return lcs
}

// check compares what the drizzle migrator and `ctxflow migrate` produce, and exercises adopt on the drizzle database.
func check(ctx context.Context, cfg config) error {
	admin, err := openAdmin(cfg)
	if err != nil {
		return err
	}
	defer func() { _ = admin.Close() }()
	drizzle, err := drizzleDatabase(ctx, cfg, admin, "drizzle")
	if drizzle != nil {
		defer drizzle.drop()
	}
	if err != nil {
		return err
	}
	var d differ
	if err := d.checkCommitted(ctx, cfg, drizzle); err != nil {
		return err
	}
	gs, err := newScratch(ctx, cfg, admin, "go")
	if gs != nil {
		defer gs.drop()
	}
	if err != nil {
		return err
	}
	if err := runMigrator(ctx, gs, "up"); err != nil {
		return err
	}
	if err := d.compare(ctx, drizzle, gs, "drizzle migrator vs goose baseline"); err != nil {
		return err
	}
	if err := d.checkAdopt(ctx, drizzle, gs); err != nil {
		return err
	}
	if d.failed > 0 {
		return fmt.Errorf("%d comparison(s) failed", d.failed)
	}
	fmt.Println("baseline: up to date; both migrators produce the same schema")
	return nil
}

// checkCommitted compares the committed baseline and manifest with what the drizzle database produces.
func (d *differ) checkCommitted(ctx context.Context, cfg config, drizzle *scratch) error {
	man, last, err := manifest(cfg.repo)
	if err != nil {
		return err
	}
	dump, err := drizzle.dump(ctx, false)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot("migrations")
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	committed, _ := root.ReadFile(baselineFile)
	committedMan, _ := root.ReadFile(manifestFile)
	d.same("committed baseline is up to date (else run `go run ./cmd/baseline generate`)", string(committed), baselineText(dump, last))
	d.same("committed drizzle manifest is up to date", string(committedMan), string(man))
	return nil
}

// checkAdopt adopts the drizzle database: schema untouched, `up` is a no-op, and the version table is read-only for the app role.
func (d *differ) checkAdopt(ctx context.Context, drizzle, gs *scratch) error {
	if err := runMigrator(ctx, drizzle, "adopt"); err != nil {
		return err
	}
	if err := runMigrator(ctx, drizzle, "up"); err != nil {
		return err
	}
	for _, db := range []*scratch{gs, drizzle} {
		got, err := db.appPrivileges(ctx)
		if err != nil {
			return err
		}
		d.same("privileges of ctxflow_app on the version table ("+db.name+")", "goose_db_version SELECT\n", got)
	}
	return d.compare(ctx, drizzle, gs, "after adopt, drizzle database vs goose database")
}

// compare checks the normalized schema dump, the data dump and the catalog ACLs of two databases.
func (d *differ) compare(ctx context.Context, a, b *scratch, what string) error {
	for _, kind := range []struct {
		name string
		get  func(*scratch) (string, error)
	}{
		{"schema", func(s *scratch) (string, error) { return s.dump(ctx, false) }},
		{"data", func(s *scratch) (string, error) { return s.dump(ctx, true) }},
		{"catalog owners and ACLs", func(s *scratch) (string, error) { return s.catalog(ctx) }},
	} {
		want, err := kind.get(a)
		if err != nil {
			return err
		}
		got, err := kind.get(b)
		if err != nil {
			return err
		}
		d.same(kind.name+": "+what, want, got)
	}
	return nil
}

// runMigrator runs `ctxflow migrate <cmd>` on s through the library (the same code as the command).
func runMigrator(ctx context.Context, s *scratch, cmd string) error {
	env := map[string]string{migrate.URLVar: s.ownerURL()}
	fmt.Printf("== ctxflow migrate %s on %s\n", cmd, s.name)
	return migrate.Run(ctx, []string{cmd}, func(k string) string { return env[k] }, os.Stdout)
}
