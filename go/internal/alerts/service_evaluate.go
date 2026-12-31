package alerts

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// EvaluateKind is the periodic kind that evaluates the due rules of every organization.
const EvaluateKind = "alerts.evaluate"

const (
	evaluateInterval = time.Minute
	// passLimit is the most rules of one pass.
	passLimit = 200
	// passBudget is how long a pass starts new readings for.
	passBudget = 40 * time.Second
	// readTimeout is how long the reading of a group may take, all its statements together.
	readTimeout = 5 * time.Second
	// stepTimeout leaves the readings started inside the budget the time to end and be written.
	stepTimeout = 90 * time.Second
)

// EvalResult is what one pass did.
type EvalResult struct {
	Rules    int `json:"rules"`
	Groups   int `json:"groups"`
	Fired    int `json:"fired"`
	Resolved int `json:"resolved"`
	Slow     int `json:"slow"`
	Failed   int `json:"failed"`
}

// Evaluator evaluates the due rules. Its pool is its own and small, so the evaluation never takes the connections of
// the requests.
type Evaluator struct {
	pool    *db.Pool
	readers Readers
	notices Notices
	log     *slog.Logger
	now     func() time.Time
	reads   atomic.Int64
}

// NewEvaluator returns an Evaluator that writes on pool and reads with readers, which should work on the same pool.
func NewEvaluator(pool *db.Pool, readers Readers, notices Notices, log *slog.Logger) *Evaluator {
	return &Evaluator{pool: pool, readers: readers, notices: notices, log: log, now: time.Now}
}

// GroupReads is the readings the evaluator has made since it started.
func (e *Evaluator) GroupReads() int64 { return e.reads.Load() }

// RegisterEvaluation registers the periodic kind that runs e.
func RegisterEvaluation(r *runs.Runner, e *Evaluator) error {
	_, err := runs.Register(r, runs.Kind[struct{}, struct{}, EvalResult]{
		Name: EvaluateKind, Level: runs.Instance, Interval: evaluateInterval, StepTimeout: stepTimeout,
		External: runs.External(
			func(ctx context.Context, tx runs.Tx, _ runs.StepInput[struct{}, struct{}]) ([]DueRulesRow, error) {
				unscoped, err := tx.Instance()
				if err != nil {
					return nil, err
				}
				return queryDueRules(ctx, unscoped, passLimit)
			},
			e.pass,
			func(_ context.Context, _ runs.Tx, _ runs.StepInput[struct{}, struct{}], out EvalResult) (runs.StepResult[struct{}, EvalResult], error) {
				return runs.StepResult[struct{}, EvalResult]{Finished: true, Result: out}, nil
			},
		),
	})
	return err
}

// group is the rules that share one reading: the same family of the same environment over the same window. The filter
// of a rule is always empty, so it does not take part.
type group struct {
	tenantID, environmentID, family string
	window                          time.Duration
}

type grouped struct {
	group
	rules []AlertRule
}

// groupRules groups the rules by reading, in the order of the rules.
func groupRules(rules []AlertRule) []grouped {
	out := []grouped{}
	index := map[group]int{}
	for _, r := range rules {
		metric, ok := findMetric(r.Metric)
		if !ok {
			continue
		}
		key := group{r.TenantID, r.EnvironmentID, metric.Family, time.Duration(r.WindowSeconds) * time.Second}
		i, seen := index[key]
		if !seen {
			i = len(out)
			index[key] = i
			out = append(out, grouped{group: key})
		}
		out[i].rules = append(out[i].rules, r)
	}
	return out
}

// pass reads each group of due rules once and writes each rule in a transaction of its own. A group that cannot start
// within the budget, or whose reading takes too long, is slow and due again in the next pass.
func (e *Evaluator) pass(ctx context.Context, due []DueRulesRow) (EvalResult, error) {
	start := e.now()
	var out EvalResult
	rules, err := e.load(ctx, due)
	if err != nil {
		return out, err
	}
	out.Rules = len(rules)
	for _, g := range groupRules(rules) {
		if e.now().Sub(start) > passBudget {
			e.slow(ctx, g, start, &out)
			continue
		}
		e.evaluate(ctx, g, start, &out)
	}
	return out, ctx.Err()
}

// load reads the due rules, one transaction per environment, in the order they are due.
func (e *Evaluator) load(ctx context.Context, due []DueRulesRow) ([]AlertRule, error) {
	type scope struct{ tenantID, environmentID string }
	ids := map[scope][]string{}
	for _, d := range due {
		key := scope{d.TenantID, d.EnvironmentID}
		ids[key] = append(ids[key], d.ID)
	}
	found := map[string]AlertRule{}
	for key, wanted := range ids {
		err := db.WithEnvironment(ctx, e.pool, key.tenantID, "", key.environmentID, db.EnvironmentOptions{},
			func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
				rows, err := queryRulesByID(ctx, tx, RulesByIDParams{TenantID: env.TenantID, ProjectID: env.ProjectID, Ids: wanted})
				for _, r := range rows {
					found[r.ID] = r
				}
				return err
			})
		if err != nil && !gone(err) { // an environment deleted meanwhile has no rules to run
			return nil, err
		}
	}
	out := make([]AlertRule, 0, len(found))
	for _, d := range due {
		if r, ok := found[d.ID]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}

func (e *Evaluator) evaluate(ctx context.Context, g grouped, start time.Time, out *EvalResult) {
	out.Groups++
	e.reads.Add(1)
	c := tenant.Context{TenantID: g.tenantID, ProjectID: g.rules[0].ProjectID}
	budget, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	read, err := readFamily(withReadLimit(budget, readTimeout), e.readers, g.family, c, g.environmentID,
		g.window, start.Truncate(time.Minute))
	switch {
	case err != nil && (timedOut(err) || errors.Is(budget.Err(), context.DeadlineExceeded)):
		e.slow(ctx, g, start, out)
		return
	case err != nil:
		e.log.Error("alert reading failed", "family", g.family, "environment", g.environmentID, "err", err)
		out.Failed += len(g.rules)
		e.postpone(ctx, g, nil, func(r AlertRule) time.Time { return start.Add(cadenceOf(r)) })
		return
	}
	for _, r := range g.rules {
		if err := e.write(ctx, r, read, start, out); err != nil {
			e.log.Error("alert rule not evaluated", "rule", r.ID, "err", err)
			out.Failed++
		}
	}
}

func cadenceOf(r AlertRule) time.Duration {
	return cadence(time.Duration(r.WindowSeconds) * time.Second)
}

// slow marks the rules of a group that was not read; they stay due, behind the ones that waited longer.
func (e *Evaluator) slow(ctx context.Context, g grouped, start time.Time, out *EvalResult) {
	out.Slow += len(g.rules)
	e.postpone(ctx, g, new(OutcomeSlow), func(AlertRule) time.Time { return start })
}

func (e *Evaluator) postpone(ctx context.Context, g grouped, outcome *string, next func(AlertRule) time.Time) {
	for _, r := range g.rules {
		err := e.inRule(ctx, r, func(ctx context.Context, tx db.TenantTx, rule AlertRule) error {
			return deferRule(ctx, tx, PostponeRuleParams{
				LastOutcome: outcome, NextEvalAt: next(rule), TenantID: rule.TenantID, ProjectID: rule.ProjectID, ID: rule.ID,
			})
		})
		if err != nil {
			e.log.Error("alert rule not postponed", "rule", r.ID, "err", err)
		}
	}
}

// inRule runs fn holding the rule, unless it is no longer due, was changed or another evaluator has it.
func (e *Evaluator) inRule(ctx context.Context, r AlertRule, fn func(context.Context, db.TenantTx, AlertRule) error) error {
	err := db.WithEnvironment(ctx, e.pool, r.TenantID, "", r.EnvironmentID, db.EnvironmentOptions{},
		func(ctx context.Context, tx db.TenantTx, _ db.Environment) error {
			rule, ok, err := holdDueRule(ctx, tx, LockDueRuleParams{
				TenantID: r.TenantID, ProjectID: r.ProjectID, ID: r.ID, UpdatedAt: r.UpdatedAt,
			})
			if err != nil || !ok {
				return err
			}
			return fn(ctx, tx, rule)
		})
	if gone(err) {
		return nil
	}
	return err
}

// write applies one reading to one rule: the outcome, the episode and the notice commit together.
func (e *Evaluator) write(ctx context.Context, r AlertRule, read reading, start time.Time, out *EvalResult) error {
	var done step
	err := e.inRule(ctx, r, func(ctx context.Context, tx db.TenantTx, rule AlertRule) error {
		open, err := findOpenEpisode(ctx, tx, OpenEpisodeParams{TenantID: rule.TenantID, ProjectID: rule.ProjectID, RuleID: rule.ID})
		if err != nil {
			return err
		}
		now := e.now()
		v := judge(conditionOf(rule), read, rule.CreatedAt, now)
		done = advance(rule, progress{open: open, okStreak: rule.OkStreak}, v, now)
		if err := applyStep(ctx, tx, e.notices, rule, done); err != nil {
			return err
		}
		return storeEvaluation(ctx, tx, SaveEvaluationParams{
			LastEvaluatedAt: &now, LastOutcome: v.outcome, LastValue: v.value, OkStreak: done.okStreak,
			NextEvalAt: start.Add(cadenceOf(rule)), TenantID: rule.TenantID, ProjectID: rule.ProjectID, ID: rule.ID,
		})
	})
	if err != nil {
		return err
	}
	if done.started {
		out.Fired++
	}
	if done.resolve {
		out.Resolved++
	}
	return nil
}

func conditionOf(r AlertRule) Condition {
	return Condition{
		Metric: r.Metric, Stat: r.Stat, Comparator: r.Comparator, Threshold: r.Threshold,
		Window: time.Duration(r.WindowSeconds) * time.Second, MinSamples: int(r.MinSamples),
	}
}

// gone is whether the environment of a rule was deleted meanwhile.
func gone(err error) bool {
	refused, ok := errors.AsType[*apierr.Error](err)
	return ok && refused.Code == apierr.NotFound
}
