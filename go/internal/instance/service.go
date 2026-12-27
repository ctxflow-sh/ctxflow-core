package instance

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/projection"
)

// ProjectionTag is the tag of the code that writes the span rows from the ledger: a chain written with another tag
// needs a full re-projection.
var ProjectionTag = projection.ProjectionTag

// maxPendingRebuild is the most chains the rebuild status counts; one more is read to know that there are more.
const maxPendingRebuild = 1000

// Entitler gives what an organization may use; the license module implements it.
type Entitler interface {
	Entitlements(ctx context.Context, tenantID string) (license.Entitlements, error)
	LicenseStatus(ctx context.Context) (license.Status, error)
	OrgBuyURL(instanceID, orgID string) *string
	AccountURL() *string
}

// Meter reads the usage counters of an organization; the limits module implements it.
type Meter interface {
	MonthSpans(ctx context.Context, tenantID string, at time.Time) (int64, error)
	DailyUsed(ctx context.Context, tenantID string, name limits.Name, at time.Time) (int64, error)
}

// DemoAgent says whether the demo agent service can chat; the demoagent client implements it.
type DemoAgent interface {
	Chat(ctx context.Context) bool
}

// Service holds the use cases of the instance module.
type Service struct {
	repo  *Repo
	cfg   Config
	ent   Entitler
	meter Meter
	log   *slog.Logger
	demo  DemoAgent
	now   func() time.Time
	// onPending is called, without waiting, when the rebuild status finds chains pending.
	onPending func()
}

// OnRebuildPending sets what the rebuild status starts when chains are pending (the background rebuild). Call it
// before the service serves requests.
func (s *Service) OnRebuildPending(f func()) { s.onPending = f }

// NewService returns a Service that reads through repo. demo is used only when cfg has a demo agent.
func NewService(repo *Repo, cfg Config, ent Entitler, meter Meter, demo DemoAgent, log *slog.Logger) *Service {
	return &Service{repo: repo, cfg: cfg, ent: ent, meter: meter, log: log, demo: demo, now: time.Now}
}

// IngestHealth compares the newest ledger event of the whole deployment with the threshold, by the database clock.
func (s *Service) IngestHealth(ctx context.Context) (IngestHealth, error) {
	if s.cfg.IngestStaleHours == nil {
		return ingestHealthOf(nil, nil), nil
	}
	age, found, err := s.repo.IngestAgeSeconds(ctx)
	if err != nil {
		return IngestHealth{}, err
	}
	if !found {
		return ingestHealthOf(s.cfg.IngestStaleHours, nil), nil
	}
	return ingestHealthOf(s.cfg.IngestStaleHours, &age), nil
}

// PendingRebuild counts the chains still waiting to be rebuilt, up to a cap, and whether more wait.
func (s *Service) PendingRebuild(ctx context.Context) (pending int, capped bool, err error) {
	n, err := s.repo.PendingRebuildChains(ctx, ProjectionTag, maxPendingRebuild+1)
	if err != nil {
		return 0, false, err
	}
	if n > 0 && s.onPending != nil {
		s.onPending()
	}
	return int(min(n, maxPendingRebuild)), n > maxPendingRebuild, nil
}

// DemoAgentStatus says whether the demo agent is on and can chat (its health, kept for a minute).
func (s *Service) DemoAgentStatus(ctx context.Context) (enabled, chat bool) {
	if s.cfg.DemoAgent == nil {
		return false, false
	}
	return true, s.demo.Chat(ctx)
}

// Usage is the month's span usage of an organization against its effective limits.
type Usage struct {
	Month   string
	Spans   int64
	Quota   *int64
	HardCap *int64
	// Metered is true when the organization has the spans_metered feature.
	Metered bool
	// WarnAt is the spans at which the early warning starts; nil for none.
	WarnAt   *int64
	ResetsAt time.Time
	Exports  ExportUsage
}

// ExportUsage is the exports of today (UTC) against export.per_day.
type ExportUsage struct {
	Used     int64
	Limit    *int64
	ResetsAt time.Time
}

// Usage reads the usage of an organization.
func (s *Service) Usage(ctx context.Context, tenantID string) (Usage, error) {
	now := s.now()
	ent, err := s.ent.Entitlements(ctx, tenantID)
	if err != nil {
		return Usage{}, err
	}
	spans, err := s.meter.MonthSpans(ctx, tenantID, now)
	if err != nil {
		return Usage{}, err
	}
	exported, err := s.meter.DailyUsed(ctx, tenantID, limits.ExportPerDay, now)
	if err != nil {
		return Usage{}, err
	}
	u := Usage{
		Month:    limits.UTCMonthStart(now).Format("2006-01"),
		Spans:    spans,
		ResetsAt: limits.NextUTCMonthStart(now),
		Exports:  ExportUsage{Used: exported, ResetsAt: limits.NextUTCDayStart(now)},
	}
	if v, ok := ent.Limits[string(limits.SpansPerMonth)]; ok {
		q := int64(v) // a limit is a positive whole number by rule (limits.positiveInteger)
		u.Quota = &q
	}
	u.Metered = ent.HasFeature(license.FeatureSpansMetered)
	if !u.Metered {
		if v, ok := limits.HardCapOf(ent.Limits); ok {
			u.HardCap = &v
		}
		if v, ok := limits.WarnAtOf(ent.Limits); ok {
			u.WarnAt = &v
		}
	}
	if v, ok := ent.Limits[string(limits.ExportPerDay)]; ok {
		l := int64(v)
		u.Exports.Limit = &l
	}
	return u, nil
}

// roleCheckBudget is how long the boot waits for the database to answer the role check (it may start later than the
// app, as in compose). Past it the boot fails: it never serves without the check.
const roleCheckBudget = 60 * time.Second

// readRole reads the role of the connection, retrying with a growing pause until roleCheckBudget is spent.
func (s *Service) readRole(ctx context.Context) (DBRole, error) {
	deadline := s.now().Add(roleCheckBudget)
	pause := 500 * time.Millisecond
	for {
		role, err := s.repo.CurrentRole(ctx)
		if err == nil {
			return role, nil
		}
		if s.now().Add(pause).After(deadline) || ctx.Err() != nil {
			return DBRole{}, fmt.Errorf("the database role could not be checked, so the start is refused: %w", err)
		}
		s.log.Warn("database role not checked yet, retrying", "error", err.Error())
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
		pause = min(pause*2, 8*time.Second)
	}
}

// AssertAppRole refuses a database role that skips row-level security (a superuser, or with BYPASSRLS): with it the
// tenant isolation does not apply. CTXFLOW_ALLOW_PRIVILEGED_DB_ROLE=1 turns the error into a warning.
func (s *Service) AssertAppRole(ctx context.Context) error {
	role, err := s.readRole(ctx)
	if err != nil {
		return err
	}
	if !role.Privileged {
		return nil
	}
	kind := "BYPASSRLS"
	if role.Superuser {
		kind = "SUPERUSER"
	}
	message := fmt.Sprintf("The database role %q has %s, so row-level security does not apply to the app. Connect as the unprivileged ctxflow_app role.", role.Name, kind)
	if s.cfg.AllowPrivilegedRole {
		s.log.Warn(message + " (allowed by CTXFLOW_ALLOW_PRIVILEGED_DB_ROLE=1)")
		return nil
	}
	return fmt.Errorf("%s Set CTXFLOW_ALLOW_PRIVILEGED_DB_ROLE=1 only to accept this risk", message)
}
