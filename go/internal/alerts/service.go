package alerts

import (
	"context"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/names"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/projectscope"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// Entitlements says the limits of an organization; the license service implements it.
type Entitlements interface {
	Entitlements(ctx context.Context, tenantID string) (license.Entitlements, error)
}

// Service holds the use cases of the alert rules and their episodes.
type Service struct {
	trail   audit.Source
	pool    *db.Pool
	ent     Entitlements
	readers Readers
	notices Notices
	sender  sender
	meter   Meter
	baseURL string
	now     func() time.Time
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool, ent Entitlements, readers Readers, notices Notices, channels Channels, trail audit.Source, log *slog.Logger) *Service {
	return &Service{
		trail: trail, pool: pool, ent: ent, readers: readers, notices: notices, meter: channels.Meter, baseURL: channels.BaseURL,
		sender: sender{cfg: channels.Config, mailer: channels.Mailer, log: log}, now: time.Now,
	}
}

// Rule is a rule with its state.
type Rule struct {
	AlertRule
	// OpenSince is the start of the open episode, nil when the rule is not firing.
	OpenSince *time.Time
	Silenced  bool
	State     string
	// ChannelIDs is the channels the rule sends to, never nil.
	ChannelIDs []string
}

func (s *Service) view(r AlertRule, openSince *time.Time) Rule {
	quiet := silenced(r.SilencedUntil, s.now())
	return Rule{AlertRule: r, OpenSince: openSince, Silenced: quiet, State: stateOf(r.Enabled, openSince != nil, quiet, r.LastOutcome)}
}

// Spec is what a caller says about a rule. MinSamples is nil for the default and RepeatEvery empty for none.
type Spec struct {
	Name, Metric, Stat, Comparator, Severity, RepeatEvery string
	Filter                                                map[string]string
	Threshold                                             float64
	WindowSeconds                                         int
	MinSamples                                            *int
	ChannelIDs                                            []string
}

// check validates what the contract does not, and returns the spec with its name trimmed and its defaults.
func (p Spec) check() (Spec, error) {
	name, err := names.Trim(p.Name, maxNameLength)
	if err != nil {
		return p, err
	}
	p.Name = name
	if _, err := metricOf(p.Metric, p.Stat); err != nil {
		return p, err
	}
	if err := checkFilter(p.Filter); err != nil {
		return p, err
	}
	if math.IsNaN(p.Threshold) || math.IsInf(p.Threshold, 0) {
		return p, invalid("threshold", "expected a finite number")
	}
	if p.MinSamples == nil {
		p.MinSamples = new(defaultMinSamples)
	}
	if *p.MinSamples < 1 || *p.MinSamples > maxMinSamples {
		return p, invalid("minSamples", "out of range")
	}
	return p, nil
}

func checkFilter(filter map[string]string) error {
	if len(filter) > 0 {
		return invalid("filter", "filters are not supported yet: send {}")
	}
	return nil
}

// Patch is a change of a rule; a nil field stays. Silence is "off", "indefinite" or how long.
type Patch struct {
	Name, Metric, Stat, Comparator, Severity, RepeatEvery, Silence *string
	Filter                                                         map[string]string
	ChannelIDs                                                     []string // nil stays
	Threshold                                                      *float64
	WindowSeconds, MinSamples                                      *int
	Enabled                                                        *bool
}

// onlySilence is whether the patch changes nothing but the silence.
func (p Patch) onlySilence() bool {
	others := []bool{
		p.Name != nil, p.Metric != nil, p.Stat != nil, p.Comparator != nil, p.Severity != nil, p.RepeatEvery != nil,
		p.Filter != nil, p.ChannelIDs != nil, p.Threshold != nil, p.WindowSeconds != nil, p.MinSamples != nil, p.Enabled != nil,
	}
	for _, set := range others {
		if set {
			return false
		}
	}
	return true
}

// specOf is the stored rule as a spec, the base a patch changes.
func specOf(r AlertRule) Spec {
	return Spec{
		Name: r.Name, Metric: r.Metric, Stat: r.Stat, Comparator: r.Comparator, Severity: r.Severity,
		RepeatEvery: repeatName(r.RepeatSeconds), Threshold: r.Threshold, WindowSeconds: int(r.WindowSeconds),
		MinSamples: new(int(r.MinSamples)),
	}
}

func (p Patch) apply(to Spec) Spec {
	ptrx.Apply(&to.Name, p.Name)
	ptrx.Apply(&to.Metric, p.Metric)
	ptrx.Apply(&to.Stat, p.Stat)
	ptrx.Apply(&to.Comparator, p.Comparator)
	ptrx.Apply(&to.Severity, p.Severity)
	ptrx.Apply(&to.RepeatEvery, p.RepeatEvery)
	ptrx.Apply(&to.Threshold, p.Threshold)
	ptrx.Apply(&to.WindowSeconds, p.WindowSeconds)
	if p.MinSamples != nil {
		to.MinSamples = p.MinSamples
	}
	to.Filter = p.Filter
	return to
}

// sameCondition is whether two specs watch the same thing, so an open episode still means what it did.
func sameCondition(a, b Spec) bool {
	return a.Metric == b.Metric && a.Stat == b.Stat && a.Comparator == b.Comparator && a.Threshold == b.Threshold &&
		a.WindowSeconds == b.WindowSeconds && *a.MinSamples == *b.MinSamples
}

// Metrics is the catalogue of what the rules of a project can watch.
func (s *Service) Metrics(ctx context.Context, c tenant.Context, projectID string) ([]Metric, error) {
	err := projectscope.Run(ctx, s.pool, c, projectID, true, func(context.Context, db.TenantTx) error { return nil })
	if err != nil {
		return nil, err
	}
	return Metrics(), nil
}

// List is the rules of a project, oldest first; an empty environmentID is every environment.
func (s *Service) List(ctx context.Context, c tenant.Context, projectID, environmentID string) ([]Rule, error) {
	return readProject(ctx, s, c, projectID, func(ctx context.Context, tx db.TenantTx) ([]Rule, error) {
		return s.rules(ctx, tx, ListRulesParams{TenantID: c.TenantID, ProjectID: projectID, EnvironmentID: environmentID})
	})
}

// readProject reads from a project of the caller in one snapshot.
func readProject[T any](ctx context.Context, s *Service, c tenant.Context, projectID string, read func(context.Context, db.TenantTx) (T, error)) (out T, err error) {
	err = projectscope.Run(ctx, s.pool, c, projectID, true, func(ctx context.Context, tx db.TenantTx) error {
		out, err = read(ctx, tx)
		return err
	})
	return out, err
}

func (s *Service) rules(ctx context.Context, tx db.TenantTx, p ListRulesParams) ([]Rule, error) {
	rows, err := queryRules(ctx, tx, p)
	if err != nil {
		return nil, err
	}
	out := make([]Rule, 0, len(rows))
	for _, r := range rows {
		rule := s.view(r.AlertRule, r.OpenSince)
		rule.ChannelIDs = r.ChannelIds
		out = append(out, rule)
	}
	return out, nil
}

func (s *Service) rule(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) (Rule, error) {
	found, err := s.rules(ctx, tx, ListRulesParams{TenantID: tenantID, ProjectID: projectID, ID: id})
	if err != nil {
		return Rule{}, err
	}
	if len(found) == 0 {
		return Rule{}, apierr.NewNotFound(ruleNotFound)
	}
	return found[0], nil
}

// Get is one rule of a project.
func (s *Service) Get(ctx context.Context, c tenant.Context, projectID, id string) (Rule, error) {
	return readOne(ctx, s, c, projectID, id, ruleNotFound, s.rule)
}

// readOne reads the thing id of a project of the caller with read; no id is NOT_FOUND with missing.
func readOne[T any](ctx context.Context, s *Service, c tenant.Context, projectID, id, missing string,
	read func(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) (T, error),
) (T, error) {
	if id == "" {
		var none T
		return none, apierr.NewNotFound(missing)
	}
	return readProject(ctx, s, c, projectID, func(ctx context.Context, tx db.TenantTx) (T, error) {
		return read(ctx, tx, c.TenantID, projectID, id)
	})
}

// Create adds a rule to an environment of a project; LIMIT_EXCEEDED at the limit of the organization.
func (s *Service) Create(ctx context.Context, c tenant.Context, projectID, environmentID string, spec Spec) (out Rule, err error) {
	spec, err = spec.check()
	if err != nil {
		return Rule{}, err
	}
	ent, err := s.ent.Entitlements(ctx, c.TenantID)
	if err != nil {
		return Rule{}, err
	}
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return Rule{}, err
	}
	err = projectscope.Run(ctx, s.pool, c, projectID, false, func(ctx context.Context, tx db.TenantTx) error {
		if _, _, err := environmentNames(ctx, tx, c.TenantID, projectID, environmentID); err != nil {
			return err
		}
		if err := admit(ctx, tx, c.TenantID, limits.Effective(ent.Limits)); err != nil {
			return err
		}
		row, err := addRule(ctx, tx, InsertRuleParams{
			ID: uuid.NewString(), TenantID: c.TenantID, ProjectID: projectID, EnvironmentID: environmentID,
			Name: spec.Name, Metric: spec.Metric, Stat: spec.Stat, Comparator: spec.Comparator, Threshold: spec.Threshold,
			WindowSeconds: wire.Int32(spec.WindowSeconds), MinSamples: wire.Int32(*spec.MinSamples), Severity: spec.Severity,
			RepeatSeconds: repeatSeconds(spec.RepeatEvery), CreatedBy: new(c.AuditRef()),
		})
		if err != nil {
			return err
		}
		if err := setRuleChannels(ctx, tx, row, spec.ChannelIDs); err != nil {
			return err
		}
		if out, err = s.rule(ctx, tx, c.TenantID, projectID, row.ID); err != nil {
			return err
		}
		e := ruleEvent(audit.AlertRuleCreated, out)
		e.After = ruleFields(out)
		return rec.Record(ctx, tx, e)
	})
	return out, err
}

// admit is LIMIT_EXCEEDED when the organization has all the rules it may. The lock makes concurrent creators count one
// after the other.
func admit(ctx context.Context, tx db.TenantTx, tenantID string, effective limits.Effective) error {
	if _, limited := effective[string(limits.AlertRulesMax)]; !limited {
		return nil
	}
	if err := holdLimit(ctx, tx, string(limits.AlertRulesMax)+":"+tenantID); err != nil {
		return err
	}
	used, err := countAll(ctx, tx)
	if err != nil {
		return err
	}
	return effective.Check(limits.AlertRulesMax, used)
}

// Update changes a rule. Silencing needs less than any other change. A change of the condition, and disabling, close
// the open episode.
func (s *Service) Update(ctx context.Context, c tenant.Context, projectID, id string, patch Patch) (out Rule, err error) {
	if !patch.onlySilence() && !auth.Role(c.Role).Allows(auth.Permissions{"alertRule": {"configure"}}) {
		return Rule{}, apierr.NewForbidden("")
	}
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return Rule{}, err
	}
	err = projectscope.Run(ctx, s.pool, c, projectID, false, func(ctx context.Context, tx db.TenantTx) error {
		old, err := holdRule(ctx, tx, c, projectID, id)
		if err != nil {
			return err
		}
		if _, _, err := environmentNames(ctx, tx, c.TenantID, projectID, old.EnvironmentID); err != nil {
			return err
		}
		before, err := s.rule(ctx, tx, c.TenantID, projectID, id)
		if err != nil {
			return err
		}
		if err := s.change(ctx, tx, old, patch); err != nil {
			return err
		}
		if out, err = s.rule(ctx, tx, c.TenantID, projectID, id); err != nil {
			return err
		}
		e := ruleEvent(audit.AlertRuleUpdated, out)
		e.Before, e.After = ruleFields(before), ruleFields(out)
		return rec.Record(ctx, tx, e)
	})
	return out, err
}

// change writes the patch on a locked rule and closes the episode the change makes obsolete.
func (s *Service) change(ctx context.Context, tx db.TenantTx, old AlertRule, patch Patch) error {
	spec, err := patch.apply(specOf(old)).check()
	if err != nil {
		return err
	}
	now := s.now()
	next := UpdateRuleParams{
		Name: spec.Name, Metric: spec.Metric, Stat: spec.Stat, Comparator: spec.Comparator, Threshold: spec.Threshold,
		WindowSeconds: wire.Int32(spec.WindowSeconds), MinSamples: wire.Int32(*spec.MinSamples), Severity: spec.Severity,
		RepeatSeconds: repeatSeconds(spec.RepeatEvery), Enabled: old.Enabled, SilencedUntil: old.SilencedUntil,
		NextEvalAt: old.NextEvalAt, LastEvaluatedAt: old.LastEvaluatedAt, LastOutcome: old.LastOutcome,
		LastValue: old.LastValue, OkStreak: old.OkStreak,
		TenantID: old.TenantID, ProjectID: old.ProjectID, ID: old.ID,
	}
	ptrx.Apply(&next.Enabled, patch.Enabled)
	if patch.Silence != nil {
		next.SilencedUntil = silenceEnd(*patch.Silence, now)
	}
	edited := !sameCondition(specOf(old), spec)
	if edited || next.Enabled != old.Enabled {
		next.NextEvalAt, next.LastEvaluatedAt, next.LastOutcome, next.LastValue, next.OkStreak = now, nil, nil, nil, 0
	}
	switch {
	case old.Enabled && !next.Enabled:
		err = endEpisode(ctx, tx, s.notices, old, EndDisabled, s.baseURL, now)
	case edited:
		err = endEpisode(ctx, tx, s.notices, old, EndEdited, s.baseURL, now)
	}
	if err != nil {
		return err
	}
	if patch.ChannelIDs != nil {
		if err := setRuleChannels(ctx, tx, old, patch.ChannelIDs); err != nil {
			return err
		}
	}
	return changeRule(ctx, tx, next)
}

// setRuleChannels makes ids the channels of a rule; VALIDATION for one the project does not have.
func setRuleChannels(ctx context.Context, tx db.TenantTx, r AlertRule, ids []string) error {
	ids = distinct(ids)
	if len(ids) > maxRuleChannels {
		return invalid("channelIds", "a rule has at most 5 channels")
	}
	held, err := keepChannels(ctx, tx, HoldChannelsParams{TenantID: r.TenantID, ProjectID: r.ProjectID, Ids: ids})
	if err != nil {
		return err
	}
	if len(held) != len(ids) {
		return invalid("channelIds", "every channel must be one of the project")
	}
	return replaceRuleChannels(ctx, tx, AddRuleChannelsParams{TenantID: r.TenantID, ProjectID: r.ProjectID, RuleID: r.ID, ChannelIds: ids})
}

// Delete marks a rule as deleted: its open episode ends, its channels are unlinked, what was not sent yet is dropped
// and its notice ends. Its episodes stay in the history.
func (s *Service) Delete(ctx context.Context, c tenant.Context, projectID, id string) error {
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return err
	}
	return projectscope.Run(ctx, s.pool, c, projectID, false, func(ctx context.Context, tx db.TenantTx) error {
		rule, err := holdRule(ctx, tx, c, projectID, id)
		if err != nil {
			return err
		}
		before, err := s.rule(ctx, tx, c.TenantID, projectID, id)
		if err != nil {
			return err
		}
		if _, err := closeEpisode(ctx, tx, rule, EndDeleted, s.now()); err != nil {
			return err
		}
		// Open episode or not: the notice of one that had already ended goes too.
		if err := resolveNotice(ctx, tx, s.notices, rule); err != nil {
			return err
		}
		if err := setRuleChannels(ctx, tx, rule, nil); err != nil {
			return err
		}
		if err := dropPending(ctx, tx, DropPendingDeliveriesParams{TenantID: c.TenantID, ProjectID: projectID, RuleID: id}); err != nil {
			return err
		}
		if err := dropRule(ctx, tx, DeleteRuleParams{TenantID: c.TenantID, ProjectID: projectID, ID: id}); err != nil {
			return err
		}
		e := ruleEvent(audit.AlertRuleDeleted, before)
		e.Before = ruleFields(before)
		return rec.Record(ctx, tx, e)
	})
}
