// Command baseline generates and checks the goose baseline (migrations/00001_baseline.sql).
//
// The baseline is the schema that the drizzle migrations of server/db/migrations produce; later schema changes are
// goose files after it.
//
//	go run ./cmd/baseline generate   migrate a scratch database with scripts/db-migrate.ts, dump it, write the
//	                                 baseline and the drizzle manifest
//	go run ./cmd/baseline check      write nothing; exit 1 when the committed files are stale or when a database
//	                                 migrated by `ctxflow migrate` differs from one migrated by the drizzle migrator
//
// Run it from the go/ directory. It needs a Postgres superuser (CTXFLOW_BASELINE_ADMIN_URL, default the compose
// database, with its password in CTXFLOW_BASELINE_ADMIN_URL or the libpq environment), psql, pg_dump (the server major
// version or newer), node with the repository dependencies installed, and diff. Scratch databases are dropped at the end.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "baseline:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: baseline generate|check")
	}
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	switch args[0] {
	case "generate":
		return generate(ctx, cfg)
	case "check":
		return check(ctx, cfg)
	default:
		return fmt.Errorf("unknown command %q; usage: baseline generate|check", args[0])
	}
}
