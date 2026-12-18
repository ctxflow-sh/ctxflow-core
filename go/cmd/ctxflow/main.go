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
	"strings"
	"syscall"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/credentials"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/entitlements"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/environments"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/envkeys"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/instance"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/organizations"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/config"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/httpserver"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/logging"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/migrate"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/projects"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/purge"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/testbuild"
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

	acfg, mailer, err := accountSettings(cfg, logger)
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

	authCfg := auth.Config{Secret: cfg.AuthSecret, BaseURL: cfg.BaseURL, TrustedIPHeader: cfg.TrustedIPHeader, InstanceAdmins: cfg.InstanceAdmins}
	ent, ledgerRetention, err := entitlementsFromEnv()
	if err != nil {
		return err
	}
	purger := purge.NewService(ctx, pool, logger)
	accounts := auth.NewAccounts(pool, acfg, mailer, purger, logger)
	authenticator := auth.NewAuthenticator(auth.NewService(pool), authCfg)
	contract := api.New(api.Config{Auth: authenticator, Logger: logger, Version: version})
	instance.Register(contract, instance.NewRepo(pool))
	auth.RegisterRoutes(contract, accounts, authenticator, authCfg)
	registerTenancy(contract, pool, ent, purger, ledgerRetention)
	orgs := organizations.NewService(pool, ent, mailer, cfg.BaseURL, logger)
	organizations.RegisterAuth(contract, orgs, authenticator, logger)
	organizations.Register(contract, orgs, purger)
	testbuild.Register(contract, testbuild.Hooks{
		Tasks: map[string]func(context.Context) error{
			"purge:sweep": func(ctx context.Context) error { _, err := purger.Sweep(ctx); return err },
		},
		PurgeIdle: purger.WhenIdle,
	})
	serviceKeyMaxDays, err := credentials.ParseServiceMaxDays(cfg.ServiceKeyMaxDays)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	credentials.Register(contract, credentials.NewService(pool, logger, serviceKeyMaxDays))
	apiHandler, err := contract.Handler()
	if err != nil {
		return fmt.Errorf("build the API: %w", err)
	}
	handler := auth.Middleware(authCfg, apiHandler)

	ready := func(a net.Addr) { logger.Info("server listening", "addr", a.String()) }
	if err := httpserver.Run(ctx, cfg.Addr(), handler, shutdownGrace, ready); err != nil {
		return err
	}
	logger.Info("server stopped")
	return nil
}

// accountSettings reads the sign-in, sign-up and mail settings and refuses an invalid combination.
func accountSettings(cfg config.Serve, logger *slog.Logger) (auth.AccountsConfig, *mail.Mailer, error) {
	mailer, mailErr := mail.New(cfg.Mail, logger)
	if mailErr != nil {
		return auth.AccountsConfig{}, nil, mailErr
	}
	// Mail only matters for the default: an explicit list never reads the mail configuration.
	methods, methodsErr := auth.ParseMethods(cfg.AuthMethods, strings.TrimSpace(cfg.AuthMethods) == "" && mailer.Configured())
	signup, signupErr := auth.ParseSignupMode(cfg.Signup)
	if err := errors.Join(methodsErr, signupErr); err != nil {
		return auth.AccountsConfig{}, nil, err
	}
	if err := mailer.Check(methods.Has(auth.MethodMagicLink)); err != nil {
		return auth.AccountsConfig{}, nil, err
	}
	social := map[string]auth.OAuthCredentials{}
	if cfg.GoogleClientID != "" && cfg.GoogleClientSecret != "" {
		social["google"] = auth.OAuthCredentials{ClientID: cfg.GoogleClientID, ClientSecret: cfg.GoogleClientSecret}
	}
	if cfg.GitHubClientID != "" && cfg.GitHubClientSecret != "" {
		social["github"] = auth.OAuthCredentials{ClientID: cfg.GitHubClientID, ClientSecret: cfg.GitHubClientSecret}
	}
	return auth.AccountsConfig{BaseURL: cfg.BaseURL, Methods: methods, Signup: signup, Admins: auth.InstanceAdmins(cfg.InstanceAdmins), Social: social}, mailer, nil
}

// entitlementsFromEnv reads the limits and the default ledger retention from the environment.
func entitlementsFromEnv() (*entitlements.Service, *int, error) {
	limits, err := entitlements.LimitsFromEnv(os.Getenv)
	if err != nil {
		return nil, nil, err
	}
	ledgerRetention, err := entitlements.LedgerRetentionFromEnv(os.Getenv)
	if err != nil {
		return nil, nil, err
	}
	return entitlements.NewService(limits), ledgerRetention, nil
}

// registerTenancy declares the operations of projects, environments and their ingest keys.
func registerTenancy(contract *api.API, pool *db.Pool, ent *entitlements.Service, purger *purge.Service, ledgerRetention *int) {
	projects.Register(contract, projects.NewService(pool, ent, purger, ledgerRetention))
	environments.Register(contract, environments.NewService(pool, ent, purger, ledgerRetention))
	envkeys.Register(contract, envkeys.NewService(pool))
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
