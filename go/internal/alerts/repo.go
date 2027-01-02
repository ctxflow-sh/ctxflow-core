package alerts

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

const (
	ruleNotFound        = "Alert rule not found"
	environmentNotFound = "Environment not found"
	nameTaken           = "The environment has an alert rule with this name"
)

// withReadLimit gives the transactions opened with the returned context the statement timeout d.
func withReadLimit(ctx context.Context, d time.Duration) context.Context {
	return db.WithStatementTimeout(ctx, d)
}

// timedOut is whether a statement was cancelled by its timeout.
func timedOut(err error) bool { return db.IsStatementTimeout(err) }

// queryRules returns the rules of a project that match, oldest first.
func queryRules(ctx context.Context, tx db.TenantTx, p ListRulesParams) ([]ListRulesRow, error) {
	return db.Queried(ctx, "list alert rules", New(db.Q(tx)).ListRules, p)
}

// holdRule holds one rule of the project until the transaction ends, or is NOT_FOUND.
func holdRule(ctx context.Context, tx db.TenantTx, c tenant.Context, projectID, id string) (AlertRule, error) {
	row, err := New(db.Q(tx)).LockRule(ctx, LockRuleParams{TenantID: c.TenantID, ProjectID: projectID, ID: id})
	return lookup.Or(row, err, "get alert rule", apierr.NewNotFound(ruleNotFound))
}

// holdDueRule holds the rule of an evaluation; false when it is no longer due, was changed or another evaluator has it.
func holdDueRule(ctx context.Context, tx db.TenantTx, p LockDueRuleParams) (AlertRule, bool, error) {
	row, err := New(db.Q(tx)).LockDueRule(ctx, p)
	return lookup.Found(row, err, "lock due alert rule")
}

// addRule inserts a rule; a name the environment has is a CONFLICT.
func addRule(ctx context.Context, tx db.TenantTx, p InsertRuleParams) (AlertRule, error) {
	row, err := New(db.Q(tx)).InsertRule(ctx, p)
	if err != nil {
		return AlertRule{}, ruleWriteError(err, "insert alert rule")
	}
	return row, nil
}

func changeRule(ctx context.Context, tx db.TenantTx, p UpdateRuleParams) error {
	if err := New(db.Q(tx)).UpdateRule(ctx, p); err != nil {
		return ruleWriteError(err, "update alert rule")
	}
	return nil
}

func ruleWriteError(err error, what string) error {
	if constraint, ok := db.UniqueViolation(err); ok && constraint == "alert_rule_name_uq" {
		return apierr.NewConflict(nameTaken)
	}
	return fmt.Errorf("%s: %w", what, err)
}

func dropRule(ctx context.Context, tx db.TenantTx, p DeleteRuleParams) error {
	n, err := New(db.Q(tx)).DeleteRule(ctx, p)
	return lookup.Affected(n, err, "delete alert rule", apierr.NewNotFound(ruleNotFound))
}

// dropPending removes what was not sent yet of the episodes of a rule.
func dropPending(ctx context.Context, tx db.TenantTx, p DropPendingDeliveriesParams) error {
	return db.Wrap(New(db.Q(tx)).DropPendingDeliveries(ctx, p), "drop pending deliveries")
}

// countAll is the rules of the organization of the transaction, in every project.
func countAll(ctx context.Context, tx db.TenantTx) (int64, error) {
	n, err := New(db.Q(tx)).CountOrganizationRules(ctx)
	return n, db.Wrap(err, "count alert rules")
}

// holdLimit serializes the concurrent creators of rules of an organization until the transaction ends.
func holdLimit(ctx context.Context, tx db.TenantTx, key string) error {
	return db.Wrap(New(db.Q(tx)).LockRuleLimit(ctx, key), "lock by limit")
}

// environmentNames names an environment of the project that is not deleted, or is NOT_FOUND.
func environmentNames(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) (project, environment string, err error) {
	row, err := New(db.Q(tx)).LiveEnvironment(ctx, LiveEnvironmentParams{TenantID: tenantID, ProjectID: projectID, ID: id})
	row, err = lookup.Or(row, err, "find environment", apierr.NewNotFound(environmentNotFound))
	return row.Project, row.Environment, err
}

// findOpenEpisode is the open episode of a rule, nil when it has none.
func findOpenEpisode(ctx context.Context, tx db.TenantTx, p OpenEpisodeParams) (*AlertEpisode, error) {
	row, err := New(db.Q(tx)).OpenEpisode(ctx, p)
	row, found, err := lookup.Found(row, err, "get open episode")
	if !found {
		return nil, err
	}
	return &row, nil
}

func addEpisode(ctx context.Context, tx db.TenantTx, p InsertEpisodeParams) error {
	return db.Wrap(New(db.Q(tx)).InsertEpisode(ctx, p), "insert episode")
}

func changeEpisode(ctx context.Context, tx db.TenantTx, e AlertEpisode) error {
	return db.Wrap(New(db.Q(tx)).UpdateEpisode(ctx, UpdateEpisodeParams{
		EndedAt: e.EndedAt, EndReason: e.EndReason, LastValue: e.LastValue, WorstValue: e.WorstValue, LastSentAt: e.LastSentAt,
		TenantID: e.TenantID, ProjectID: e.ProjectID, ID: e.ID,
	}), "update episode")
}

func queryEpisodes(ctx context.Context, tx db.TenantTx, p ListEpisodesParams) ([]ListEpisodesRow, error) {
	return db.Queried(ctx, "list episodes", New(db.Q(tx)).ListEpisodes, p)
}

func queryEpisodeDeliveries(ctx context.Context, tx db.TenantTx, p EpisodeDeliveriesParams) ([]EpisodeDeliveriesRow, error) {
	return db.Queried(ctx, "list episode deliveries", New(db.Q(tx)).EpisodeDeliveries, p)
}

func storeEvaluation(ctx context.Context, tx db.TenantTx, p SaveEvaluationParams) error {
	return db.Wrap(New(db.Q(tx)).SaveEvaluation(ctx, p), "save evaluation")
}

func deferRule(ctx context.Context, tx db.TenantTx, p PostponeRuleParams) error {
	return db.Wrap(New(db.Q(tx)).PostponeRule(ctx, p), "postpone rule")
}

func queryRulesByID(ctx context.Context, tx db.TenantTx, p RulesByIDParams) ([]AlertRule, error) {
	return db.Queried(ctx, "read alert rules", New(db.Q(tx)).RulesByID, p)
}

// queryDueRules is the rules of every organization that are due, oldest due first.
func queryDueRules(ctx context.Context, tx db.Unscoped, limit int32) ([]DueRulesRow, error) {
	return db.Queried(ctx, "read due alert rules", New(db.Q(tx)).DueRules, limit)
}

// purgeHistory deletes up to limit rows of the history past keeping and says how many.
func purgeHistory(ctx context.Context, tx db.Unscoped, limit, days int32) (int64, error) {
	return db.Queried(ctx, "purge alerts", New(db.Q(tx)).PurgeAlerts, PurgeAlertsParams{RowLimit: limit, Days: days})
}
