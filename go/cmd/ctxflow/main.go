// Command ctxflow is the ctxflow core server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/apikeys"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/instance"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/config"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/httpserver"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/logging"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/migrate"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
)

// shutdownGrace is how long in-flight requests get to finish after a stop signal.
const shutdownGrace = 25 * time.Second

// version is the version of this build; a release build sets it with -ldflags "-X main.version=...".
var version = "0.0.0-dev"

const usage = "usage: ctxflow serve | ctxflow migrate [up|status|adopt]"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	logger := logging.New(os.Stdout, os.Stderr, slog.LevelInfo)
	if len(args) == 0 || (args[0] != "serve" && args[0] != "migrate") || (args[0] == "serve" && len(args) != 1) {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// After the first signal, a second one kills the process instead of waiting for the drain.
	context.AfterFunc(ctx, func() {
		logger.Info("shutting down")
		stop()
	})

	var err error
	if args[0] == "migrate" {
		err = migrate.Run(ctx, args[1:], os.Getenv, os.Stdout)
	} else {
		err = serve(ctx, logger)
	}
	if err != nil {
		logger.Error("command failed", "command", args[0], "error", err.Error())
		return 1
	}
	return 0
}

func serve(ctx context.Context, logger *slog.Logger) error {
	cfg, err := config.LoadServe()
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}

	pool, err := db.Open(ctx, db.Config{URL: cfg.DatabaseURL})
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := verifySchema(ctx, logger, cfg.DatabaseURL); err != nil {
		return err
	}

	// No credential check exists yet: DenyAll refuses every guarded operation until it does.
	contract := api.New(api.Config{Auth: guard.DenyAll{}, Logger: logger, Version: version})
	instance.Register(contract, instance.NewRepo(pool))
	limits, err := ingest.ParseLimits(os.Getenv)
	if err == nil {
		err = ingest.ValidateLimits(os.Getenv)
	}
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	ingestService := ingest.NewService(pool, ledger.NewService(pool), spantext.NewService(pool), ingest.EnvHardCap{Getenv: os.Getenv}, logger)
	ingest.NewHandler(ingestService, apikeys.NewService(pool), limits, logger).Register(contract)
	handler, err := contract.Handler()
	if err != nil {
		return fmt.Errorf("build the API: %w", err)
	}

	ready := func(a net.Addr) { logger.Info("server listening", "addr", a.String()) }
	if err := httpserver.Run(ctx, cfg.Addr(), handler, shutdownGrace, ready); err != nil {
		return err
	}
	logger.Info("server stopped")
	return nil
}

// verifySchema refuses to start on a database behind the build. A database that cannot be reached does not stop the
// start: health answers 503 until it is back.
func verifySchema(ctx context.Context, logger *slog.Logger, url string) error {
	sqlDB, err := migrate.Open(url)
	if err != nil {
		return err
	}
	defer func() { _ = sqlDB.Close() }() // read-only check: nothing to report on close
	ahead, err := migrate.Verify(ctx, sqlDB)
	switch {
	case errors.Is(err, migrate.ErrSchema):
		return err
	case err != nil:
		logger.Warn("schema version not checked", "error", err.Error())
	case ahead:
		logger.Warn("the database schema is newer than this build")
	}
	return nil
}
