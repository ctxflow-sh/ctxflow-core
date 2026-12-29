package analytics

import (
	"context"
	"maps"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/modelprices"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// Service holds the reads of the analytics module. Every read runs in one read-only snapshot of one environment.
type Service struct {
	pool   *db.Pool
	scores scoring.Reader
	prices PriceBooks
	now    func() time.Time
}

// PriceBooks reads the model prices of a project, in the transaction of a read of one of its environments.
type PriceBooks interface {
	Book(ctx context.Context, tx db.TenantTx, tenantID, projectID string) (modelprices.Book, error)
}

// NewService returns a Service that reads through pool.
func NewService(pool *db.Pool, scores scoring.Reader, prices PriceBooks) *Service {
	return &Service{pool: pool, scores: scores, prices: prices, now: time.Now}
}

// book is the price book of the project of the environment: one read per request.
func (s *Service) book(ctx context.Context, tx db.TenantTx, env db.Environment) (modelprices.Book, error) {
	return s.prices.Book(ctx, tx, env.TenantID, env.ProjectID)
}

// Range is the window of a view: `from` inclusive, `to` exclusive.
type Range struct {
	From, To time.Time
	// Defaulted is true when the caller left a bound out and the API filled it.
	Defaulted bool
}

// Page is a page of a keyset or offset list: its size and the cursor of the previous page.
type Page struct {
	Limit  int
	Cursor string
}

// read runs fn over the environment as the caller, in one snapshot; NOT_FOUND for an unknown one.
func (s *Service) read(ctx context.Context, c tenant.Context, environmentID string, fn func(ctx context.Context, tx db.TenantTx, env db.Environment) error) error {
	return db.WithEnvironment(ctx, s.pool, c.TenantID, c.ProjectID, environmentID, db.EnvironmentOptions{Snapshot: true},
		func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
			return fn(ctx, tx, env)
		})
}

// retrievesMemo is what agentRetrieves already answered in the snapshot of one read: the answer cannot change inside it.
// A read that asks many times (the omissions list) makes one and passes it to every call.
type retrievesMemo struct{ known map[string]bool }

func newRetrievesMemo() *retrievesMemo { return &retrievesMemo{known: map[string]bool{}} }

func invalidCursor() error {
	return apierr.Of(apierr.Validation, "Invalid cursor", apierr.ValidationData{Issues: []apierr.ValidationIssue{}})
}

// IndexHealth is the health of the index of the environment: declared-source coverage of the live chunks, ID stability, changes
// per day and the index lag, over `r`.
func (s *Service) IndexHealth(ctx context.Context, c tenant.Context, environmentID string, r Range) (out IndexHealth, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := tx.SetLocal(ctx, db.JIT(false), db.WorkMem(64)); err != nil {
			return err
		}
		present, parses, err := documentSignalsOf(ctx, tx, env)
		if err != nil {
			return err
		}
		lag, err := readIndexLag(ctx, tx, env, present, parses, r)
		if err != nil {
			return err
		}
		out = IndexHealth{
			EnvironmentID: env.EnvironmentID, AsOf: wire.ISO(r.To), Range: windowRange(&r.From, &r.To, r.Defaulted),
			Lag: lag,
		}
		if noIndex := missingWhy([]Signal{SignalIndexWrites}, present); noIndex != nil {
			out.Coverage = CoverageSection{Indexes: []IndexCoverage{}, Total: na[Ratio](*noIndex)}
			out.IDStability = na[[]IDStabilityRow](*noIndex)
			out.Daily = na[DailyChanges](*noIndex)
			return nil
		}
		coverage, err := loadCoverage(ctx, tx, env, r.To)
		if err != nil {
			return err
		}
		out.Coverage = coverageSection(coverage)
		from, to, capped := seriesWindow(r.From, r.To)
		daily, err := loadDaily(ctx, tx, env, from, to)
		if err != nil {
			return err
		}
		out.Daily = dailyFigure(daily, from, to, capped)
		comparisons, err := loadIDComparisons(ctx, tx, env, r.From, r.To)
		if err != nil {
			return err
		}
		out.IDStability = idStabilityFigure(comparisons)
		return nil
	})
	return out, err
}

// readIndexLag is the index lag of the range over the snapshot of tx.
func readIndexLag(ctx context.Context, tx db.TenantTx, env db.Environment, present map[Signal]bool, parses bool, r Range) (Figure[IndexLag], error) {
	if !present[SignalIndexWrites] {
		// The signal needs chunk ids; an upsert that names its source is a write without them.
		named, err := loadHasNamedUpsert(ctx, tx, env)
		if err != nil {
			return Figure[IndexLag]{}, err
		}
		present = maps.Clone(present)
		present[SignalIndexWrites] = named
	}
	if why := lagBlocked(present, parses); why != nil {
		return na[IndexLag](*why), nil
	}
	in, err := loadIndexLag(ctx, tx, env, r.From, r.To)
	if err != nil {
		return Figure[IndexLag]{}, err
	}
	return indexLagFigure(in), nil
}

// documentSignalsOf reads the signals as the document views see them; parses says whether a parse names a source and
// a version.
func documentSignalsOf(ctx context.Context, tx db.TenantTx, env db.Environment) (present map[Signal]bool, parses bool, err error) {
	arms, err := loadSignalArms(ctx, tx, env)
	if err != nil {
		return nil, false, err
	}
	hasDocument, hasRecord, err := loadEventKinds(ctx, tx, env)
	if err != nil {
		return nil, false, err
	}
	return documentSignals(arms.present(), hasDocument, hasRecord), arms.SourceReadsParse, nil
}

// SourceFreshness is the freshness of the sources: the totals over every source and one page of rows. The cursor
// carries the position and the instant, so the pages of a list agree.
func (s *Service) SourceFreshness(ctx context.Context, c tenant.Context, environmentID string, r Range, p Page) (out SourceFreshness, err error) {
	var cursor *offsetCursor
	if p.Cursor != "" {
		parsed, ok := parseOffsetCursor(p.Cursor)
		if !ok {
			return out, invalidCursor()
		}
		cursor = &parsed
	}
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		documents, _, err := documentSignalsOf(ctx, tx, env)
		if err != nil {
			return err
		}
		out, err = readSources(ctx, tx, env, documents, r, p, cursor)
		return err
	})
	return out, err
}

// readSources is the totals and the page of source rows over the snapshot of tx; present is the signals as the
// document views see them.
func readSources(ctx context.Context, tx db.TenantTx, env db.Environment, present map[Signal]bool, r Range, p Page, cursor *offsetCursor) (SourceFreshness, error) {
	asOf, offset := r.To, 0
	if cursor != nil {
		asOf, offset = cursor.AsOf, cursor.Offset
	}
	out := SourceFreshness{EnvironmentID: env.EnvironmentID, Range: windowRange(&r.From, &r.To, r.Defaulted), Sort: "deleted_indexed_first", Items: []SourceRow{}}
	if noSource := missingWhy([]Signal{SignalSourceReads}, present); noSource != nil {
		out.Totals = SourcesTotals{
			Observed: na[int](*noSource), ChangedInRange: na[int](*noSource),
			DeletedIndexed: na[int](*noSource), IndexBehind: na[int](*noSource),
		}
		return out, nil
	}
	noIndex := missingWhy([]Signal{SignalIndexWrites}, present)
	totals, rows, err := loadSources(ctx, tx, env, r.From, asOf, noIndex == nil, offset, p.Limit+1)
	if err != nil {
		return out, err
	}
	page := rows[:min(len(rows), p.Limit)]
	ids := make([]string, len(page))
	for i, row := range page {
		ids[i] = row.SourceID
	}
	series, err := loadSourceVersions(ctx, tx, env, ids, "document")
	if err != nil {
		return out, err
	}
	titles, err := loadSourceTitles(ctx, tx, env, ids)
	if err != nil {
		return out, err
	}
	out.Items = sourceRows(page, series, titles, noIndex)
	out.Totals = sourcesTotalsOf(totals, noIndex)
	if len(rows) > p.Limit {
		out.NextCursor = new(encodeCursor(page[len(page)-1].RN, asOf.UnixMilli()))
	}
	return out, nil
}

// RecordsRead is the records the tools read in the turns of the window, by declared data source, with the ones
// written. The range is at most the 30 days before its end: an open one is bounded. Offset-paged at one instant.
func (s *Service) RecordsRead(ctx context.Context, c tenant.Context, environmentID string, r Range, p Page) (out RecordsRead, err error) {
	offset, asOf, err := s.offsetPosition(p.Cursor)
	if err != nil {
		return out, err
	}
	to := r.To.Truncate(time.Millisecond)
	from := maxTime(r.From.Truncate(time.Millisecond), to.Add(-maxWindow))
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		rows, err := loadRecords(ctx, tx, env, from, to, asOf, offset, p.Limit+1)
		if err != nil {
			return err
		}
		defaulted := r.Defaulted || wire.ISO(from) != wire.ISO(r.From)
		out = RecordsRead{
			EnvironmentID: env.EnvironmentID, Range: appliedRange(&from, &to, defaulted, ""),
			Items: make([]RecordSourceRow, 0, len(rows)), NextCursor: nextOffsetCursor(len(rows), p.Limit, offset, asOf),
		}
		for _, row := range rows[:min(len(rows), p.Limit)] {
			out.Items = append(out.Items, RecordSourceRow(row))
		}
		return nil
	})
	return out, err
}

// RecordVersions is the records of a window one by one: the latest read, the latest written version, its writer and
// time. Latest activity first, paged by offset at one instant. source keeps one data source when it is not nil.
func (s *Service) RecordVersions(ctx context.Context, c tenant.Context, environmentID string, r Range, source *string, p Page) (out RecordVersionsPage, err error) {
	offset, asOf, err := s.offsetPosition(p.Cursor)
	if err != nil {
		return out, err
	}
	from, to := r.From.Truncate(time.Millisecond), r.To.Truncate(time.Millisecond)
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		rows, err := loadRecordVersions(ctx, tx, env, from, to, asOf, source, offset, p.Limit+1)
		if err != nil {
			return err
		}
		out = RecordVersionsPage{
			Window: AppliedWindow{From: wire.ISO(from), To: wire.ISO(to)},
			Items:  make([]RecordVersionRow, 0, len(rows)), NextCursor: nextOffsetCursor(len(rows), p.Limit, offset, asOf),
		}
		for _, row := range rows[:min(len(rows), p.Limit)] {
			out.Items = append(out.Items, recordVersionRowOf(row))
		}
		return nil
	})
	return out, err
}

// offsetPosition is where an offset-paged read starts: the offset and instant of its cursor, else 0 and now.
func (s *Service) offsetPosition(cursor string) (offset int, asOf time.Time, err error) {
	if cursor == "" {
		return 0, s.now().UTC().Truncate(time.Millisecond), nil
	}
	parsed, ok := parseOffsetCursor(cursor)
	if !ok {
		return 0, time.Time{}, invalidCursor()
	}
	return parsed.Offset, parsed.AsOf, nil
}

// Delivered is the chunks given to the model in the range, counted once per turn. It is unavailable without retrieval ids.
func (s *Service) Delivered(ctx context.Context, c tenant.Context, environmentID string, r Range) (out Delivered, err error) {
	err = s.readWithSignals(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment, present map[Signal]bool) (err error) {
		out, err = deliveredIn(ctx, tx, env, present, r)
		return err
	})
	return out, err
}

// deliveredIn is Delivered over the snapshot of tx.
func deliveredIn(ctx context.Context, tx db.TenantTx, env db.Environment, present map[Signal]bool, r Range) (Delivered, error) {
	out := Delivered{EnvironmentID: env.EnvironmentID, Range: windowRange(&r.From, &r.To, r.Defaulted)}
	needs := []Signal{SignalRetrievalIDs}
	if why := unavailableWithout(needs, present); why != nil {
		why.docsPath = firstGuidePath(needs)
		out.Result = na[DeliveredContent](*why)
		return out, nil
	}
	totals, docs, err := loadDelivered(ctx, tx, env, r.From, r.To)
	if err != nil {
		return out, err
	}
	out.Result = available(deliveredContent(totals, docs))
	return out, nil
}

// Capabilities is every signal of the environment (seen, when, state, what each unlocks), the derived rows and the
// attributes the ingest left out.
func (s *Service) Capabilities(ctx context.Context, c tenant.Context, environmentID string) (out EnvironmentCapabilities, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		arms, err := loadSignalArms(ctx, tx, env)
		if err != nil {
			return err
		}
		times, err := loadSignalTimes(ctx, tx, env, arms)
		if err != nil {
			return err
		}
		calls, reads, writes, err := loadDerived(ctx, tx, env)
		if err != nil {
			return err
		}
		raw, err := loadIgnored(ctx, tx, env)
		if err != nil {
			return err
		}
		seen := map[Signal]seenOf{}
		for sig, t := range times {
			seen[sig] = seenOf{t.First, t.Last}
		}
		out = EnvironmentCapabilities{
			EnvironmentID: env.EnvironmentID, Signals: buildSignals(seen), Derived: buildDerived(calls, reads, writes),
			IgnoredAttributes: summarizeIgnored(raw, s.now()),
		}
		return nil
	})
	return out, err
}
