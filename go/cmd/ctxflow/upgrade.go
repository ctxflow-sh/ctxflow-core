package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/migrate"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/projection"
)

// errStoppedInUpgrade says a stop signal ended the start during the migration: a clean stop, not a failure.
var errStoppedInUpgrade = errors.New("stopped during the migration")

// upgradeSchema applies the migrations before the server starts when CTXFLOW_UPGRADE_MODE is auto (the default, in the
// image and in the binary). schema-manual and manual leave the schema to `ctxflow migrate`. A stop signal during the
// migration ends it and the start with it: a migration in a transaction is rolled back, and an index build that runs
// outside one (`NO TRANSACTION`) may stop half done, which the next `migrate` run repeats.
func upgradeSchema(ctx context.Context, logger *slog.Logger, getenv func(string) string, out io.Writer) error {
	mode, err := projection.ParseUpgradeMode(getenv(projection.UpgradeModeVar))
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w (got '%s')", err, strings.TrimSpace(getenv(projection.UpgradeModeVar)))
	}
	if mode != projection.UpgradeAuto {
		return nil
	}
	if strings.TrimSpace(getenv(migrate.URLVar)) == "" {
		return fmt.Errorf("%s=auto applies the migrations at start and needs %s (the owner-role connection). Set it, or set %s=schema-manual and run `ctxflow migrate` yourself",
			projection.UpgradeModeVar, migrate.URLVar, projection.UpgradeModeVar)
	}
	logger.Info("applying the migrations before the start", "mode", string(mode))
	if err := migrate.Run(ctx, nil, getenv, out); err != nil {
		if ctx.Err() != nil {
			logger.Warn("stopped by a signal during the migration")
			return errStoppedInUpgrade
		}
		return err
	}
	return nil
}
