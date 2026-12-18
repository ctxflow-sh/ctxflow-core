package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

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
	dir := filepath.Join(repo, "server/db/migrations")
	raw, err := os.ReadFile(filepath.Join(dir, "meta/_journal.json"))
	if err != nil {
		return nil, "", fmt.Errorf("read the drizzle journal: %w", err)
	}
	var j journal
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, "", fmt.Errorf("parse the drizzle journal: %w", err)
	}
	entries := make([]migrate.Entry, 0, len(j.Entries))
	for _, e := range j.Entries {
		sql, err := os.ReadFile(filepath.Join(dir, e.Tag+".sql"))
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

// tsDatabase creates a scratch database migrated by the TypeScript migrator.
func tsDatabase(ctx context.Context, cfg config, admin *sql.DB, label string) (*scratch, error) {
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
	ts, err := tsDatabase(ctx, cfg, admin, "ts")
	if ts != nil {
		defer ts.drop()
	}
	if err != nil {
		return err
	}
	dump, err := ts.dump(ctx, false)
	if err != nil {
		return err
	}
	text := baselineText(dump, last)
	if err := os.WriteFile(cfg.baselinePath(), []byte(text), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(cfg.manifestPath(), man, 0o644); err != nil {
		return err
	}
	fmt.Printf("baseline: wrote %s (%d bytes, up to %s) and %s\n", cfg.baselinePath(), len(text), last, cfg.manifestPath())
	return nil
}

// differ collects the failed comparisons of check.
type differ struct{ failed int }

// same prints a unified diff and counts a failure when want and got differ.
func (d *differ) same(what, want, got string) error {
	if want == got {
		fmt.Printf("ok: %s\n", what)
		return nil
	}
	d.failed++
	dir, err := os.MkdirTemp("", "ctxflow-baseline-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	if err := os.WriteFile(a, []byte(want), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(b, []byte(got), 0o600); err != nil {
		return err
	}
	var diff bytes.Buffer
	cmd := exec.Command("diff", "-u", "--label", "expected", "--label", "actual", a, b)
	cmd.Stdout = &diff
	_ = cmd.Run() // exit status 1 means "differs"
	fmt.Printf("FAIL: %s differs:\n%s\n", what, diff.String())
	return nil
}

// check compares what the TypeScript migrator and `ctxflow migrate` produce, and exercises adopt on the TS database.
func check(ctx context.Context, cfg config) error {
	admin, err := openAdmin(cfg)
	if err != nil {
		return err
	}
	defer func() { _ = admin.Close() }()
	man, last, err := manifest(cfg.repo)
	if err != nil {
		return err
	}
	ts, err := tsDatabase(ctx, cfg, admin, "ts")
	if ts != nil {
		defer ts.drop()
	}
	if err != nil {
		return err
	}
	tsDump, err := ts.dump(ctx, false)
	if err != nil {
		return err
	}
	var d differ
	committed, _ := os.ReadFile(cfg.baselinePath())
	committedMan, _ := os.ReadFile(cfg.manifestPath())
	if err := d.same("committed baseline is up to date (else run `go run ./cmd/baseline generate`)", string(committed), baselineText(tsDump, last)); err != nil {
		return err
	}
	if err := d.same("committed drizzle manifest is up to date", string(committedMan), string(man)); err != nil {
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
	if err := d.compare(ctx, ts, gs, "ts migrator vs goose baseline"); err != nil {
		return err
	}

	// Adopt the TS database: schema untouched, `up` is a no-op, and the version table is read-only for the app role.
	if err := runMigrator(ctx, ts, "adopt"); err != nil {
		return err
	}
	if err := runMigrator(ctx, ts, "up"); err != nil {
		return err
	}
	for _, db := range []*scratch{gs, ts} {
		got, err := db.appPrivileges(ctx)
		if err != nil {
			return err
		}
		if err := d.same("privileges of ctxflow_app on the version table ("+db.name+")", "goose_db_version SELECT\n", got); err != nil {
			return err
		}
	}
	if err := d.compare(ctx, ts, gs, "after adopt, ts database vs goose database"); err != nil {
		return err
	}
	if d.failed > 0 {
		return fmt.Errorf("%d comparison(s) failed", d.failed)
	}
	fmt.Println("baseline: up to date; both migrators produce the same schema")
	return nil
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
		if err := d.same(kind.name+": "+what, want, got); err != nil {
			return err
		}
	}
	return nil
}

// runMigrator runs `ctxflow migrate <cmd>` on s through the library (the same code as the command).
func runMigrator(ctx context.Context, s *scratch, cmd string) error {
	env := map[string]string{migrate.URLVar: s.ownerURL()}
	fmt.Printf("== ctxflow migrate %s on %s\n", cmd, s.name)
	return migrate.Run(ctx, []string{cmd}, func(k string) string { return env[k] }, os.Stdout)
}
