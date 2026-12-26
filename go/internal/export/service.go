package export

import (
	"context"
	"slices"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// Service holds the use cases of the export.
type Service struct {
	pool *db.Pool
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool) *Service {
	return &Service{pool: pool}
}

// Opened is what an export starts with: the manifest, the score fields, the ledger seq of each environment and the time
// when it started. Rows after the cut, and scores created after that time, are not exported.
type Opened struct {
	Manifest  ManifestLine
	Fields    []ScoreFieldLine
	Cut       map[string]int64
	ScoresCut time.Time
}

// Page is one page of lines. Next is the cursor of the following page (the position of the last row read) and More is
// false when this was the last page. A page may hold fewer lines than rows that were read.
type Page[T, C any] struct {
	Lines []T
	Next  C
	More  bool
}

// Open reads the manifest and the score fields of the project and the cuts, in one snapshot. NOT_FOUND when the tenant
// has no such project, or the caller is limited to another one.
func (s *Service) Open(ctx context.Context, c tenant.Context, projectID string, at time.Time) (Opened, error) {
	if !c.CanSee(projectID) {
		return Opened{}, apierr.NewNotFound("Project not found")
	}
	sc := scope{c.TenantID, projectID}
	var out Opened
	err := db.WithTenant(ctx, s.pool, c.TenantID, db.Options{ProjectID: projectID, LimitProjectID: c.ProjectID, Snapshot: true},
		func(ctx context.Context, tx db.TenantTx) error {
			project, err := loadProject(ctx, tx, sc)
			if err != nil {
				return err
			}
			envs, err := loadEnvironments(ctx, tx, sc)
			if err != nil {
				return err
			}
			out.Cut = make(map[string]int64, len(envs))
			for _, e := range envs {
				if out.Cut[e.ID], err = loadMaxSeq(ctx, tx, sc, e.ID); err != nil {
					return err
				}
			}
			if out.Fields, err = loadScoreFields(ctx, tx, sc); err != nil {
				return err
			}
			if out.ScoresCut, err = loadNow(ctx, tx); err != nil {
				return err
			}
			out.Manifest = ManifestLine{
				Type: "manifest", FormatVersion: FormatVersion, Project: project, Environments: envs, ExportedAt: wire.ISO(at),
			}
			return nil
		})
	return out, err
}

// page runs one page read in its own snapshot transaction of the environment, with its retention floor.
func (s *Service) page(ctx context.Context, c tenant.Context, projectID, environmentID string, fn func(tx db.TenantTx, sc scope, env db.Environment) error) error {
	sc := scope{c.TenantID, projectID}
	return db.WithEnvironment(ctx, s.pool, c.TenantID, c.ProjectID, environmentID, db.EnvironmentOptions{Snapshot: true},
		func(_ context.Context, tx db.TenantTx, env db.Environment) error {
			if env.ProjectID != projectID {
				return apierr.NewNotFound("Environment not found")
			}
			return fn(tx, sc, env)
		})
}

// Events is the next page of ledger rows of an environment after seq `after`, up to the cut. Rows received before the
// retention floor are left out, as every reader leaves them out. A tombstone, or a row of a pending end-user erasure
// (hidden, not yet erased), is exported as a tombstone: never its payload or its ids.
func (s *Service) Events(ctx context.Context, c tenant.Context, projectID, environmentID string, after, cut int64) (Page[EventLine, int64], error) {
	var out Page[EventLine, int64]
	err := s.page(ctx, c, projectID, environmentID, func(tx db.TenantTx, sc scope, env db.Environment) error {
		rows, err := readEvents(ctx, tx, sc, environmentID, after, cut, env.ReceivedFrom())
		if err != nil {
			return err
		}
		traced := slicesx.Filter(rows, func(r EventsAfterRow) bool { return r.TraceID != nil })
		hidden, err := loadHidden(ctx, tx, sc, environmentID, slicesx.Distinct(traced, func(r EventsAfterRow) string { return *r.TraceID }))
		if err != nil {
			return err
		}
		out = Page[EventLine, int64]{Lines: make([]EventLine, len(rows)), Next: after, More: len(rows) == PageSize}
		for i, r := range rows {
			out.Lines[i], out.Next = eventLine(r, hidden), r.Seq
		}
		return nil
	})
	return out, err
}

// Texts is the next page of stored values of an environment after row id `after`, up to the ledger cut, from the
// retention floor; a split value is one line, rebuilt. The text of a trace of a pending end-user erasure is left out.
func (s *Service) Texts(ctx context.Context, c tenant.Context, projectID, environmentID string, after, cut int64) (Page[TextLine, int64], error) {
	var out Page[TextLine, int64]
	err := s.page(ctx, c, projectID, environmentID, func(tx db.TenantTx, sc scope, env db.Environment) error {
		rows, err := readTexts(ctx, tx, sc, environmentID, after, cut, env.ReceivedFrom())
		if err != nil {
			return err
		}
		hidden, err := loadHidden(ctx, tx, sc, environmentID, slicesx.Distinct(rows, func(r TextAfterRow) string { return r.TraceID }))
		if err != nil {
			return err
		}
		values, read, err := pageValues(ctx, tx, sc, environmentID, rows, hidden, env.ReceivedFrom())
		if err != nil {
			return err
		}
		out = Page[TextLine, int64]{Next: after, More: len(rows) == PageSize || read < len(rows)}
		if read > 0 {
			out.Next = rows[read-1].ID
		}
		out.Lines, err = textLines(ctx, tx, sc, environmentID, values)
		return err
	})
	return out, err
}

// pageValues are the values of the page among rows, the hidden traces left out, and how many rows it took: it ends at
// PageBytes of text. The parts are read for a few values at a time, so that little is read past the end.
func pageValues(ctx context.Context, tx db.TenantTx, sc scope, environmentID string, rows []TextAfterRow, hidden map[string]time.Time, from time.Time) ([]storedValue, int, error) {
	var out []storedValue
	read, size := 0, 0
	for batch := range slices.Chunk(rows, partsBatch) {
		values, err := readValues(ctx, tx, sc, environmentID, batch, from)
		if err != nil {
			return nil, 0, err
		}
		for _, v := range values {
			read++
			if _, gone := hidden[v.head.TraceID]; gone {
				continue
			}
			out = append(out, v)
			if size += v.size(); size >= PageBytes {
				return out, read, nil
			}
		}
	}
	return out, read, nil
}

// textLines are the lines of these values, the split ones rebuilt.
func textLines(ctx context.Context, tx db.TenantTx, sc scope, environmentID string, values []storedValue) ([]TextLine, error) {
	var ids []int64
	for _, v := range values {
		ids = append(ids, v.pieceIDs()...)
	}
	pieces, err := readPieces(ctx, tx, sc, environmentID, ids)
	if err != nil {
		return nil, err
	}
	lines := make([]TextLine, len(values))
	for i, v := range values {
		lines[i] = v.line(pieces)
	}
	return lines, nil
}

// eventLine maps a ledger row to its line; hidden says which traces show as erased.
func eventLine(r EventsAfterRow, hidden map[string]time.Time) EventLine {
	hiddenAt := r.RedactedAt
	if hiddenAt == nil && r.TraceID != nil {
		if at, ok := hidden[*r.TraceID]; ok {
			hiddenAt = &at
		}
	}
	line := EventLine{
		Type: "event", EnvironmentID: r.EnvironmentID, Seq: r.Seq, Kind: r.Kind, ReceivedAt: wire.ISO(r.ReceivedAt),
		Hash: r.Hash, PrevHash: r.PrevHash, ContentHash: r.ContentHash, RedactedAt: wire.ISOPtr(hiddenAt),
	}
	if hiddenAt != nil {
		line.Payload = []byte(TombstonePayload)
		return line
	}
	line.EventTime, line.TraceID, line.SpanID, line.Payload = wire.ISOPtr(r.EventTime), r.TraceID, r.SpanID, r.Payload
	return line
}
