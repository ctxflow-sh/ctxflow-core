package limits

import (
	"context"
	"log/slog"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// Source gives the effective limits of an organization: its license first, then the configuration.
// The license module implements it.
type Source interface {
	// Limits is the effective value of every named limit that has one, by name.
	Limits(ctx context.Context, tenantID string) (map[string]float64, error)
	// Metered is true when the organization is metered: usage over its quota is billed and no hard cap applies.
	Metered(ctx context.Context, tenantID string) (bool, error)
	// OrgLimit is the effective value of one limit, and false when it has none.
	OrgLimit(ctx context.Context, tenantID string, name Name) (float64, bool, error)
}

// Service holds the use cases of the limits module.
type Service struct {
	pool   *db.Pool
	source Source
	log    *slog.Logger
}

// NewService returns a Service that meters on pool and reads the effective limits from source.
func NewService(pool *db.Pool, source Source, log *slog.Logger) *Service {
	return &Service{pool: pool, source: source, log: log}
}

// MonthSpans is the spans an organization ingested in the UTC month of at (the sum of its environment counters).
func (s *Service) MonthSpans(ctx context.Context, tenantID string, at time.Time) (n int64, err error) {
	err = db.WithTenant(ctx, s.pool, tenantID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
		n, err = readMonthSpans(ctx, tx, tenantID, at)
		return err
	})
	return n, err
}

// HardCap is the hard cap of an organization from its effective limits, and false for no cap (always, when it is metered). Ingest fails open: a
// failed license read is logged and counts as no cap, because ingest must not drop data on an error.
func (s *Service) HardCap(ctx context.Context, tenantID string) (int64, bool) {
	metered, err := s.source.Metered(ctx, tenantID)
	if err != nil {
		s.log.Error("limits: could not read the entitlements, no hard cap", "error", err.Error())
		return 0, false
	}
	if metered {
		return 0, false
	}
	limits, err := s.source.Limits(ctx, tenantID)
	if err != nil {
		s.log.Error("limits: could not read the limits, no hard cap", "error", err.Error())
		return 0, false
	}
	return HardCapOf(limits)
}

// DailyUsed is the units of the named per-day limit an organization used on the UTC day of at. It only reads.
func (s *Service) DailyUsed(ctx context.Context, tenantID string, name Name, at time.Time) (n int64, err error) {
	err = db.WithTenant(ctx, s.pool, tenantID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
		n, err = readDailyUsed(ctx, tx, tenantID, name, at)
		return err
	})
	return n, err
}

// ConsumeDaily takes one unit of the named per-day limit of an organization, atomically. It returns false, and
// takes nothing, when the day's units are used up; it is always true when the limit is unset.
func (s *Service) ConsumeDaily(ctx context.Context, tenantID string, name Name, at time.Time) (taken bool, err error) {
	limit, ok, err := s.source.OrgLimit(ctx, tenantID, name)
	if err != nil {
		return false, err
	}
	if !ok {
		return true, nil
	}
	err = db.WithTenant(ctx, s.pool, tenantID, db.Options{}, func(ctx context.Context, tx db.TenantTx) error {
		taken, err = takeUnit(ctx, tx, tenantID, name, at, int64(limit))
		return err
	})
	return taken, err
}

// ConsumeDailyIn is ConsumeDaily in the transaction of the caller: the unit is taken or given back with the rest of
// that transaction (a use case that spends a unit only if its own write commits).
func (s *Service) ConsumeDailyIn(ctx context.Context, tx db.TenantTx, tenantID string, name Name, at time.Time) (bool, error) {
	limit, ok, err := s.source.OrgLimit(ctx, tenantID, name)
	if err != nil {
		return false, err
	}
	if !ok {
		return true, nil
	}
	return takeUnit(ctx, tx, tenantID, name, at, int64(limit))
}

// DailyUsage is how much of a per-day limit an organization used on a UTC day.
type DailyUsage struct {
	// Limit is the units per day; nil when the limit is unset.
	Limit *int64
	// Used is the units taken on the day.
	Used int64
	// ResetsAt is the start of the next UTC day, when the units are renewed.
	ResetsAt time.Time
}

// DailyUsage is the use of the named per-day limit of an organization on the UTC day of at. It only reads.
func (s *Service) DailyUsage(ctx context.Context, tenantID string, name Name, at time.Time) (DailyUsage, error) {
	limit, ok, err := s.source.OrgLimit(ctx, tenantID, name)
	if err != nil {
		return DailyUsage{}, err
	}
	used, err := s.DailyUsed(ctx, tenantID, name, at)
	if err != nil {
		return DailyUsage{}, err
	}
	u := DailyUsage{Used: used, ResetsAt: NextUTCDayStart(at)}
	if ok {
		l := int64(limit) // a limit is a positive whole number by rule (positiveInteger)
		u.Limit = &l
	}
	return u, nil
}
