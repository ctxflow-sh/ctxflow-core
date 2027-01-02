package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/alerts"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/analytics"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/evals"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/modelprices"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/notifications"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/background"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/config"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/testbuild"
)

// alertConns is the connections the evaluation of the alert rules may hold, apart from those of the requests.
const alertConns = 2

// alerting is what the server holds of the alerts besides their operations: the evaluator and its pool, both nil in the
// offline build.
type alerting struct {
	evaluator *alerts.Evaluator
	pool      *db.Pool
}

// groupReads is the readings the evaluator has made, for the test build.
func (a alerting) groupReads() int64 {
	if a.evaluator == nil {
		return 0
	}
	return a.evaluator.GroupReads()
}

// viewDeps is what the reads of the environments, and the alerts on them, are built from.
type viewDeps struct {
	pool       *db.Pool
	scores     *evals.Service
	models     evals.Models
	books      modelprices.Books
	executions *runs.Runner
	licenses   *license.Service
	trail      audit.Source
	notices    *notifications.Service
	channels   alerts.Channels
	logger     *slog.Logger
}

// openAlertPool opens the pool of the alert evaluator at url.
func openAlertPool(ctx context.Context, url string) (*db.Pool, error) {
	return db.Open(ctx, db.Config{URL: url, MaxConns: alertConns})
}

// newAlertEvaluator returns the evaluator of the alert rules on its pool, for the server and the sweep command. No alert
// metric reads a score or a cost, so its readings need neither entitlements nor list prices.
func newAlertEvaluator(pool *db.Pool, notices *notifications.Service, baseURL string, logger *slog.Logger) *alerts.Evaluator {
	readers := analytics.NewService(pool, evals.NewService(pool, nil, audit.Off()), modelprices.Books{})
	evaluator := alerts.NewEvaluator(pool, readers, notices, logger)
	evaluator.BaseURL = baseURL
	return evaluator
}

// registerViews declares the analytics reads and the evaluator runs (registerReads), then the operations of the alerts
// and, unless offline, the kind that evaluates the rules on a pool of its own at url.
func registerViews(ctx context.Context, contract *api.API, d viewDeps, url string, offline bool) (*analytics.Service, alerting, error) {
	views, err := registerReads(contract, d.pool, d.scores, d.models, d.executions, d.books, d.logger)
	if err != nil {
		return nil, alerting{}, err
	}
	alerts.Register(contract, alerts.NewService(d.pool, d.licenses, views, d.notices, d.channels, d.trail, d.logger))
	if offline {
		return views, alerting{}, nil
	}
	own, err := openAlertPool(ctx, url)
	if err != nil {
		return nil, alerting{}, err
	}
	evaluator := newAlertEvaluator(own, d.notices, d.channels.BaseURL, d.logger)
	if err := alerts.RegisterEvaluation(d.executions, evaluator); err != nil {
		return nil, alerting{}, err
	}
	deliverer := alerts.NewDeliverer(own, d.channels, d.logger)
	return views, alerting{evaluator: evaluator, pool: own}, alerts.RegisterDelivery(d.executions, deliverer)
}

// sweepLicenses is the license service of the sweep command: it reads the entitlements of the organizations as the
// server does.
func sweepLicenses(pool *db.Pool, cfg config.Sweep, logger *slog.Logger) (*license.Service, error) {
	licenseCfg, err := license.ConfigFromEnv(os.Getenv)
	if err != nil {
		return nil, fmt.Errorf("invalid configuration:\n%w", err)
	}
	licenseCfg.AuthSecret, licenseCfg.BaseURL, licenseCfg.Version = cfg.AuthSecret, cfg.BaseURL, version
	return license.NewService(pool, licenseCfg, logger, &background.Group{}), nil
}

// sweepDelivery registers, for the sweep command, the kind that sends the alert messages.
func sweepDelivery(executions *runs.Runner, pool, alertPool *db.Pool, licenses *license.Service, cfg config.Sweep, logger *slog.Logger) error {
	mailer, err := mail.New(cfg.Mail, logger)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	return alerts.RegisterDelivery(executions, alerts.NewDeliverer(alertPool, alerts.Channels{
		Config: alertChannelConfig(cfg.AuthSecret, cfg.AllowPrivateWebhooks == "1"), Mailer: mailer,
		Meter: limits.NewService(pool, licenses, logger), BaseURL: cfg.BaseURL,
	}, logger))
}

// alertChannelConfig is what the settings say about the alert channels.
func alertChannelConfig(authSecret string, allowPrivate bool) alerts.ChannelConfig {
	return alerts.ChannelConfig{AuthSecret: authSecret, AllowPrivate: allowPrivate, SlackOrigin: testbuild.SlackOrigin()}
}
