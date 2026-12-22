package evals

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

const (
	// maxSummaryWindow is the longest window of the summary, as the other aggregates.
	maxSummaryWindow = 30 * 24 * time.Hour
	day              = 24 * time.Hour
)

// ScoreWindow is the creation window of a read: from inclusive, to exclusive. A zero bound takes its default.
type ScoreWindow struct{ From, To time.Time }

// ScoreQuery is the filters and the page of a list of scores. An empty text and a nil bound filter nothing.
type ScoreQuery struct {
	ScoreWindow
	FieldID, TraceID, Source, Author string
	MinValue, MaxValue               *float64
	IncludeHistory                   bool
	Cursor                           string
	Limit                            int
}

// ScorePage is a page of scores, newest first, with the window it was read over (From is zero when it had none).
type ScorePage struct {
	Items      []ScoreView
	NextCursor *string
	ScoreWindow
}

// pageRead is the resolved window and position of a list read.
type pageRead struct {
	ScoreWindow
	beforeAt time.Time
	beforeID string
}

// resolve applies the defaults and the cursor. The window of one trace is not bounded.
func (q ScoreQuery) resolve(now time.Time) (pageRead, error) {
	var issues issueSet
	if q.IncludeHistory && q.TraceID == "" {
		issues.add("the history is read for one trace: give traceId", "includeHistory")
	}
	checkRef(&issues, q.FieldID, "fieldId")
	checkRef(&issues, q.Author, "author")
	if err := issues.err(); err != nil {
		return pageRead{}, err
	}
	if q.Cursor != "" {
		return q.resume()
	}
	return q.firstPage(now)
}

// firstPage is the read of the newest page of the window.
func (q ScoreQuery) firstPage(now time.Time) (pageRead, error) {
	out := pageRead{ScoreWindow: q.ScoreWindow, beforeID: uuid.Nil.String()}
	if out.To.IsZero() {
		out.To = now
	}
	if out.From.IsZero() && q.TraceID == "" {
		out.From = out.To.Add(-trace.DefaultWindow)
	}
	out.beforeAt = out.To
	var issues issueSet
	if !out.From.Before(out.To) {
		issues.add("`from` must be before `to`", "from")
	} else if q.TraceID == "" && out.To.Sub(out.From) > trace.MaxWindow {
		issues.add("the window is at most 366 days", "to")
	}
	return out, issues.err()
}

// resume is the read of the page after the cursor, over the window of the cursor.
func (q ScoreQuery) resume() (pageRead, error) {
	c, err := decodePageCursor(q.Cursor)
	if err != nil {
		return pageRead{}, err
	}
	var issues issueSet
	if (!q.From.IsZero() && !q.From.Equal(c.From)) || (!q.To.IsZero() && !q.To.Equal(c.To)) {
		issues.add("the cursor is of another window", "cursor")
	}
	return pageRead{From: c.From, To: c.To, beforeAt: c.At, beforeID: c.ID}, issues.err()
}

// environmentRead is a read of the scores of one environment: its transaction, the text rules of its project and its
// score fields.
type environmentRead struct {
	tx       db.TenantTx
	env      db.Environment
	settings ScoringSettingsRow
	fields   fieldIndex
}

// read runs fn in a read of one environment.
func (s *Service) read(ctx context.Context, c tenant.Context, projectID, environmentID string,
	fn func(context.Context, environmentRead) error,
) error {
	return s.inEnvironment(ctx, c, projectID, environmentID, true, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		settings, err := loadSettings(ctx, tx, env.TenantID, env.ProjectID)
		if err != nil {
			return err
		}
		fields, err := loadFields(ctx, tx, env.TenantID, env.ProjectID)
		if err != nil {
			return err
		}
		return fn(ctx, environmentRead{tx: tx, env: env, settings: settings, fields: fields})
	})
}

// ListScores returns a page of the scores of an environment.
func (s *Service) ListScores(ctx context.Context, c tenant.Context, projectID, environmentID string, q ScoreQuery) (out ScorePage, err error) {
	err = s.read(ctx, c, projectID, environmentID, func(ctx context.Context, r environmentRead) error {
		page, err := q.resolve(r.settings.Now)
		if err != nil {
			return err
		}
		rows, err := readScores(ctx, r, q, page)
		if err != nil {
			return err
		}
		out = ScorePage{ScoreWindow: page.ScoreWindow, Items: make([]ScoreView, 0, min(len(rows), q.Limit))}
		for _, row := range rows[:min(len(rows), q.Limit)] {
			out.Items = append(out.Items, ScoreView{
				Score: visible(row, r.settings.TextAfter), Field: r.fields.byID[row.ConfigID],
				TextExpired: textExpired(row, r.settings.TextAfter),
			})
		}
		if len(rows) > q.Limit {
			last := rows[q.Limit-1]
			out.NextCursor = new(encodePageCursor(pageCursor{From: page.From, To: page.To, At: last.CreatedAt, ID: last.ID}))
		}
		return nameAuthors(ctx, r.tx, r.env.TenantID, out.Items)
	})
	return out, err
}

// readScores reads one row more than the page, newest first.
func readScores(ctx context.Context, r environmentRead, q ScoreQuery, page pageRead) ([]Score, error) {
	if q.TraceID == "" {
		return currentScores(ctx, r.tx, ListCurrentScoresParams{
			TenantID: r.env.TenantID, ProjectID: r.env.ProjectID, EnvironmentID: r.env.EnvironmentID, FromTime: page.From,
			BeforeAt: page.beforeAt, BeforeID: page.beforeID, ConfigID: ptrx.NilIfZero(q.FieldID),
			Source: ptrx.NilIfZero(q.Source), Author: ptrx.NilIfZero(q.Author), MinValue: q.MinValue, MaxValue: q.MaxValue,
			PageLimit: wire.Int32(q.Limit + 1),
		})
	}
	hidden, err := erasurePending(ctx, r.tx, r.env, []string{q.TraceID})
	if err != nil || hidden {
		return nil, err
	}
	rows, err := traceScores(ctx, r.tx, ListTraceScoresParams{
		TenantID: r.env.TenantID, ProjectID: r.env.ProjectID, EnvironmentID: r.env.EnvironmentID, TraceID: q.TraceID,
	}, q.IncludeHistory)
	if err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(s Score) bool { return !q.matches(s) || !page.covers(s) })
	// The ids are canonical uuid text, so their order is the order of the database.
	slices.SortFunc(rows, func(a, b Score) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	return rows[:min(len(rows), q.Limit+1)], nil
}

// matches applies the filters of the query to a score of the trace it names, as ListCurrentScores does.
func (q ScoreQuery) matches(s Score) bool {
	return (q.FieldID == "" || s.ConfigID == q.FieldID) && (q.Source == "" || s.Source == q.Source) &&
		(q.Author == "" || s.AuthorKey == q.Author) &&
		(q.MinValue == nil || (s.ValueNum != nil && *s.ValueNum >= *q.MinValue)) &&
		(q.MaxValue == nil || (s.ValueNum != nil && *s.ValueNum <= *q.MaxValue))
}

// covers reports whether the score is in the window and after the position of the page.
func (p pageRead) covers(s Score) bool {
	if s.CreatedAt.Before(p.From) {
		return false
	}
	return s.CreatedAt.Before(p.beforeAt) || (s.CreatedAt.Equal(p.beforeAt) && s.ID < p.beforeID)
}

// DaySummary is the scores of one UTC day. Average is nil for a text field and a day with no score.
type DaySummary struct {
	Day     string
	Count   int64
	Average *float64
}

// FieldSummary is the current scores of one field and source in the window.
type FieldSummary struct {
	Field   ScoreConfig
	Source  string
	Count   int64
	Average *float64
	Days    []DaySummary
}

// ScoreSummary is the figures of the window.
type ScoreSummary struct {
	Items []FieldSummary
	ScoreWindow
}

// ScoreSummary counts and averages the current scores per field and source, with a daily series.
func (s *Service) ScoreSummary(ctx context.Context, c tenant.Context, projectID, environmentID string, w ScoreWindow) (out ScoreSummary, err error) {
	err = s.read(ctx, c, projectID, environmentID, func(ctx context.Context, r environmentRead) error {
		window, err := w.resolveSummary(r.settings.Now)
		if err != nil {
			return err
		}
		rows, err := readDays(ctx, r.tx, ScoreDaysParams{
			TenantID: r.env.TenantID, ProjectID: r.env.ProjectID, EnvironmentID: r.env.EnvironmentID,
			FromTime: window.From, ToTime: window.To,
		})
		if err != nil {
			return err
		}
		out = ScoreSummary{ScoreWindow: window, Items: summarize(rows, r.fields, window)}
		return nil
	})
	return out, err
}

func (w ScoreWindow) resolveSummary(now time.Time) (ScoreWindow, error) {
	if w.To.IsZero() {
		w.To = now
	}
	if w.From.IsZero() {
		w.From = w.To.Add(-trace.DefaultWindow)
	}
	var issues issueSet
	if !w.From.Before(w.To) {
		issues.add("`from` must be before `to`", "from")
	} else if w.To.Sub(w.From) > maxSummaryWindow {
		issues.add("the window is at most 30 days", "to")
	}
	return w, issues.err()
}

// summarize turns the rows per day (ordered by field, source and day) into one entry per field and source, with every
// day of the window.
func summarize(rows []ScoreDaysRow, fields fieldIndex, w ScoreWindow) []FieldSummary {
	var days []string
	for d := w.From.UTC().Truncate(day); d.Before(w.To); d = d.Add(day) {
		days = append(days, d.Format(time.DateOnly))
	}
	out := []FieldSummary{}
	for len(rows) > 0 {
		first := rows[0]
		n := slices.IndexFunc(rows, func(r ScoreDaysRow) bool { return r.ConfigID != first.ConfigID || r.Source != first.Source })
		if n < 0 {
			n = len(rows)
		}
		out = append(out, fieldSummary(fields.byID[first.ConfigID], first.Source, rows[:n], days))
		rows = rows[n:]
	}
	return out
}

func fieldSummary(f ScoreConfig, source string, rows []ScoreDaysRow, days []string) FieldSummary {
	out := FieldSummary{Field: f, Source: source, Days: make([]DaySummary, len(days))}
	byDay := make(map[string]ScoreDaysRow, len(rows))
	valued, total := int64(0), 0.0
	for _, r := range rows {
		byDay[r.Day] = r
		out.Count, valued, total = out.Count+r.Scores, valued+r.Valued, total+r.Total
	}
	out.Average = average(total, valued)
	for i, d := range days {
		r := byDay[d]
		out.Days[i] = DaySummary{Day: d, Count: r.Scores, Average: average(r.Total, r.Valued)}
	}
	return out
}

func average(total float64, n int64) *float64 {
	if n == 0 {
		return nil
	}
	return new(total / float64(n))
}
