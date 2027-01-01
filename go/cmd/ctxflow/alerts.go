package main

import (
	"context"
	"log/slog"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/alerts"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/analytics"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/evals"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/modelprices"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/notifications"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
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
	notices    *notifications.Service
	logger     *slog.Logger
}

// openAlertPool opens the pool of the alert evaluator at url.
func openAlertPool(ctx context.Context, url string) (*db.Pool, error) {
	return db.Open(ctx, db.Config{URL: url, MaxConns: alertConns})
}

// newAlertEvaluator returns the evaluator of the alert rules on its pool, for the server and the sweep command. No alert
// metric reads a score or a cost, so its readings need neither entitlements nor list prices.
func newAlertEvaluator(pool *db.Pool, notices *notifications.Service, logger *slog.Logger) *alerts.Evaluator {
	readers := analytics.NewService(pool, evals.NewService(pool, nil), modelprices.Books{})
	return alerts.NewEvaluator(pool, readers, notices, logger)
}

// registerViews declares the analytics reads and the evaluator runs (registerReads), then the operations of the alerts
// and, unless offline, the kind that evaluates the rules on a pool of its own at url.
func registerViews(ctx context.Context, contract *api.API, d viewDeps, url string, offline bool) (*analytics.Service, alerting, error) {
	views, err := registerReads(contract, d.pool, d.scores, d.models, d.executions, d.books, d.logger)
	if err != nil {
		return nil, alerting{}, err
	}
	alerts.Register(contract, alerts.NewService(d.pool, d.licenses, views, d.notices))
	if offline {
		return views, alerting{}, nil
	}
	own, err := openAlertPool(ctx, url)
	if err != nil {
		return nil, alerting{}, err
	}
	evaluator := newAlertEvaluator(own, d.notices, d.logger)
	return views, alerting{evaluator: evaluator, pool: own}, alerts.RegisterEvaluation(d.executions, evaluator)
}
