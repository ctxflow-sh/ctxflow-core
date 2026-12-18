package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/config"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// writeOpenAPI prints the OpenAPI document of every operation (the internal view, which the web app's client is
// generated from), or with --public the document the server serves at /api/v1/openapi.json. It needs no database and
// no configuration: the environment of the process is ignored so the same build always prints the same document.
func writeOpenAPI(ctx context.Context, logger *slog.Logger, args []string, out io.Writer) error {
	view := api.ViewInternal
	switch {
	case len(args) == 1 && args[0] == "--public":
		view = api.ViewPublic
	case len(args) != 0:
		return errors.New("usage: ctxflow openapi [--public]")
	}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "CTXFLOW_") || strings.HasPrefix(name, "BETTER_AUTH_") || strings.HasPrefix(name, "NITRO_") {
			if err := os.Unsetenv(name); err != nil {
				return err
			}
		}
	}
	version = "0.0.0" // the build version would make the committed document change with every release
	cfg := config.Serve{
		DatabaseURL: "postgres://openapi@localhost/openapi",
		AuthSecret:  strings.Repeat("openapi-document-only-", 2),
		BaseURL:     "http://localhost:3000",
	}
	st, err := loadSettings(cfg, logger)
	if err != nil {
		return err
	}
	// The pool connects on first use, and an offline assembly never uses it.
	pool, err := db.Open(ctx, db.Config{URL: cfg.DatabaseURL})
	if err != nil {
		return err
	}
	defer pool.Close()
	a, err := assemble(ctx, logger, cfg, st, pool, true)
	if err != nil {
		return err
	}
	spec, err := a.contract.Spec(view)
	if err != nil {
		return fmt.Errorf("render the OpenAPI document: %w", err)
	}
	_, err = out.Write(spec)
	return err
}
