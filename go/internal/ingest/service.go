package ingest

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/evals"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/background"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
)

// ignoredWriteEvery is the least time between two writes of the ignored attributes of one environment.
const ignoredWriteEvery = time.Minute

// ErrHardCap means the organization is at or over its monthly span hard cap.
var ErrHardCap = errors.New("monthly span limit reached")

// Service is the use case of ingestion: from a decoded request to the ledger.
type Service struct {
	pool   *db.Pool
	ledger *ledger.Service
	texts  *spantext.Service
	scorer Scorer
	hooks  []HookFactory
	cap    HardCapSource
	log    *slog.Logger
	now    func() time.Time
	bg     *background.Group

	mu      sync.Mutex
	pending map[string]*pendingIgnored
}

type pendingIgnored struct {
	tally *Tally
	tried time.Time
	chain ledger.Context
}

// HookFactory makes the append hook of a chain. The hooks of a Service run in the append transaction, after the one
// that stores the text.
type HookFactory func(ledger.Context) ledger.AppendHook

// NewService returns a Service; hardCap says the monthly hard cap of an organization, hooks the extra append hooks. The
// writes that follow a response go through bg, so shutdown can wait for them.
func NewService(pool *db.Pool, l *ledger.Service, t *spantext.Service, scorer Scorer, hardCap HardCapSource, log *slog.Logger, bg *background.Group, hooks ...HookFactory) *Service {
	return &Service{pool: pool, ledger: l, texts: t, scorer: scorer, hooks: hooks, cap: hardCap, log: log, now: time.Now, bg: bg, pending: map[string]*pendingIgnored{}}
}

// StoresText is the "Store text" setting of the project of the chain.
func (s *Service) StoresText(ctx context.Context, c ledger.Context) (bool, error) {
	return s.texts.ProjectStoresText(ctx, c)
}

// Ingest splits a decoded request, checks the monthly hard cap and appends it. It returns what it left out of an
// accepted request. It returns ErrHardCap when the
// organization is at or over the cap, ledger.ErrBatchTooLarge for a batch over the append limit, and a RejectionError or
// TooLargeError for a request the conventions refuse.
func (s *Service) Ingest(ctx context.Context, c ledger.Context, request *TraceRequest, storeText bool, limits Limits) (LeftOut, error) {
	batch, err := ToLedgerBatch(request, storeText, limits)
	if err != nil {
		return LeftOut{}, err
	}
	if len(batch.Batch.Spans) > 0 {
		if err := s.checkHardCap(ctx, c); err != nil {
			return LeftOut{}, err
		}
		if err := s.append(ctx, c, batch); err != nil {
			return LeftOut{}, err
		}
	}
	s.recordIgnored(c, batch.Ignored)
	return batch.Ignored.left, nil
}

// append appends the spans of a request with their texts and the scores of their evaluation events, and counts in the
// ignored ones the scores that could not be stored.
func (s *Service) append(ctx context.Context, c ledger.Context, batch Result) error {
	hook := s.hookOf(c, batch.Texts)
	var failed []evals.Failed
	if len(batch.Evaluations) > 0 {
		o, err := s.scoreOptions(ctx, c)
		if err != nil {
			// A trace is not dropped because the limits could not be read.
			s.log.Error("limits: could not read the limits, the default score field limit applies", "error", err)
		}
		hook = ledger.ComposeHooks(hook, s.scoreHook(c, o, batch.Evaluations, &failed))
	}
	if _, err := s.ledger.Append(ctx, c, batch.Batch, hook); err != nil {
		return err
	}
	for _, f := range failed {
		// A trace under a pending erasure keeps nothing, which is not a problem of the data.
		if !f.Erased {
			batch.Ignored.leave(causeEvaluationNotStored, evaluationEventName+": "+f.Summary, 1)
		}
	}
	return nil
}

// checkHardCap refuses a request when the organization ingested its hard cap of spans this month. No cap, no query.
func (s *Service) checkHardCap(ctx context.Context, c ledger.Context) error {
	limit, ok, err := s.cap.HardCap(ctx, c.TenantID)
	if err != nil {
		// Ingest fails open: it must not drop data because the limits could not be read.
		s.log.Error("limits: could not read the limits, no hard cap", "error", err)
		return nil
	}
	if !ok {
		return nil
	}
	var used int64
	err = db.WithTenant(ctx, s.pool, c.TenantID, db.Options{}, func(ctx context.Context, tx db.TenantTx) (err error) {
		used, err = spansInMonth(ctx, tx, c.TenantID, s.now())
		return err
	})
	if err != nil {
		return err
	}
	if used >= limit {
		return ErrHardCap
	}
	return nil
}

// recordIgnored keeps what was left out of a request and writes it in the background, at most once a minute per
// environment: what was left out is counted, never silent.
func (s *Service) recordIgnored(c ledger.Context, tally *Tally) {
	s.mu.Lock()
	entry, ok := s.pending[c.EnvironmentID]
	if !ok {
		if tally.Total() == 0 {
			s.mu.Unlock()
			return
		}
		entry = &pendingIgnored{tally: NewTally(), chain: c}
		s.pending[c.EnvironmentID] = entry
	}
	entry.tally.Merge(tally)
	now := s.now()
	if entry.tally.Total() == 0 || now.Sub(entry.tried) < ignoredWriteEvery {
		s.mu.Unlock()
		return
	}
	entry.tried = now
	batch := entry.tally
	entry.tally = NewTally()
	s.mu.Unlock()
	s.bg.Go(func() {
		ctx, cancel := s.bg.Detached(context.Background(), 30*time.Second)
		defer cancel()
		s.writeIgnored(ctx, c, batch, now, entry)
	})
}

// writeIgnored stores a tally; on failure it goes back to the entry, to be written with the next one.
func (s *Service) writeIgnored(ctx context.Context, c ledger.Context, batch *Tally, now time.Time, entry *pendingIgnored) {
	err := db.WithTenant(ctx, s.pool, c.TenantID, db.Options{ProjectID: c.ProjectID}, func(ctx context.Context, tx db.TenantTx) error {
		return mergeIgnored(ctx, tx, c, batch, now)
	})
	if err != nil {
		s.mu.Lock()
		entry.tally.Merge(batch)
		s.mu.Unlock()
		s.log.Error("ingest: ignored attributes not recorded", "error", err)
	}
}

// Flush writes every pending ignored tally now, whatever the once-a-minute limit says. It is for shutdown, when no
// more requests arrive; each environment is tried once, and ctx bounds the whole.
func (s *Service) Flush(ctx context.Context) {
	type job struct {
		entry *pendingIgnored
		batch *Tally
	}
	var jobs []job
	s.mu.Lock()
	for _, e := range s.pending {
		if e.tally.Total() > 0 {
			jobs = append(jobs, job{e, e.tally})
			e.tally = NewTally()
		}
	}
	s.mu.Unlock()
	now := s.now()
	for _, j := range jobs {
		s.writeIgnored(ctx, j.entry.chain, j.batch, now, j.entry)
	}
}

// hookOf is the append hook of a chain: the one of the text, then the extra ones.
func (s *Service) hookOf(c ledger.Context, texts []spantext.SpanTexts) ledger.AppendHook {
	hooks := []ledger.AppendHook{spantext.Hook(c, texts)}
	for _, f := range s.hooks {
		hooks = append(hooks, f(c))
	}
	return ledger.ComposeHooks(hooks...)
}
