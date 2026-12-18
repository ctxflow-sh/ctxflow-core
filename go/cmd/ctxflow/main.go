// Command ctxflow is the ctxflow core server.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/instance"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/config"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/httpserver"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/logging"
)

// shutdownGrace is how long in-flight requests get to finish after a stop signal.
const shutdownGrace = 25 * time.Second

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	logger := logging.New(os.Stdout, os.Stderr, slog.LevelInfo)
	if len(args) != 1 || args[0] != "serve" {
		fmt.Fprintln(os.Stderr, "usage: ctxflow serve")
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// After the first signal, a second one kills the process instead of waiting for the drain.
	context.AfterFunc(ctx, func() {
		logger.Info("shutting down")
		stop()
	})

	if err := serve(ctx, logger); err != nil {
		logger.Error("serve failed", "error", err.Error())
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

	mux := http.NewServeMux()
	instance.Routes(mux, instance.NewRepo(pool))

	ready := func(a net.Addr) { logger.Info("server listening", "addr", a.String()) }
	if err := httpserver.Run(ctx, cfg.Addr(), mux, shutdownGrace, ready); err != nil {
		return err
	}
	logger.Info("server stopped")
	return nil
}
