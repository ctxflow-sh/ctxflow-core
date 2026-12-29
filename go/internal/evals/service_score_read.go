package evals

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/pagecursor"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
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
	// ConversationRef keeps the scores of one conversation; not with TraceID.
	ConversationRef    string
	MinValue, MaxValue *float64
	IncludeHistory     bool
	Cursor             string
	Limit              int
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

// oneTarget reports that the query is of the scores of one trace or one conversation.
func (q ScoreQuery) oneTarget() bool { return q.TraceID != "" || q.ConversationRef != "" }

// filters identifies what a cursor was read with: the environment and every filter, but not the window.
func (q ScoreQuery) filters(environmentID string) string {
	bound := func(v *float64) string {
		if v == nil {
			return ""
		}
		return strconv.FormatFloat(*v, 'g', -1, 64)
	}
	return wire.StableRef("score-cursor", environmentID, q.TraceID, q.ConversationRef, q.FieldID, q.Source, q.Author,
		bound(q.MinValue), bound(q.MaxValue), strconv.FormatBool(q.IncludeHistory))
}

// resolve applies the defaults and the cursor. The window of one trace or conversation is not bounded.
func (q ScoreQuery) resolve(environmentID string, now time.Time) (pageRead, error) {
	var issues issueSet
	if q.IncludeHistory && !q.oneTarget() {
		issues.add("the history is read for one target: give traceId or conversationRef", "includeHistory")
	}
	if q.TraceID != "" && q.ConversationRef != "" {
		issues.add(oneTargetMessage, "conversationRef")
	}
	checkRef(&issues, q.FieldID, "fieldId")
	checkRef(&issues, q.Author, "author")
	if err := issues.err(); err != nil {
		return pageRead{}, err
	}
	if q.Cursor != "" {
		return q.resume(environmentID)
	}
	return q.firstPage(now)
}

// firstPage is the read of the newest page of the window.
func (q ScoreQuery) firstPage(now time.Time) (pageRead, error) {
	out := pageRead{ScoreWindow: q.ScoreWindow, beforeID: uuid.Nil.String()}
	if out.To.IsZero() {
		out.To = now
	}
	if out.From.IsZero() && !q.oneTarget() {
		out.From = out.To.Add(-trace.DefaultWindow)
	}
	out.beforeAt = out.To
	return out, q.checkWindow(out.ScoreWindow)
}

// checkWindow refuses an empty window, and one of over 366 days for a read that is not of one target.
func (q ScoreQuery) checkWindow(w ScoreWindow) error {
	var issues issueSet
	if !w.From.Before(w.To) {
		issues.add("`from` must be before `to`", "from")
	} else if !q.oneTarget() && w.To.Sub(w.From) > trace.MaxWindow {
		issues.add("the window is at most 366 days", "to")
	}
	return issues.err()
}

// resume is the read of the page after the cursor, over the window of the cursor. A bound may be given again, as the
// answer wrote it (to the millisecond).
func (q ScoreQuery) resume(environmentID string) (pageRead, error) {
	c, err := decodePageCursor(q.Cursor)
	if err != nil {
		return pageRead{}, err
	}
	differs := func(given, carried time.Time) bool { return !given.IsZero() && wire.ISO(given) != wire.ISO(carried) }
	if c.Filters != q.filters(environmentID) || differs(q.From, c.From) || differs(q.To, c.To) {
		return pageRead{}, apierr.NewInvalid("the cursor is of another query", "cursor")
	}
	// A position after the window would read scores created past its end.
	if c.At.After(c.To) {
		return pageRead{}, invalidCursor()
	}
	window := ScoreWindow{From: c.From, To: c.To}
	return pageRead{ScoreWindow: window, beforeAt: c.At, beforeID: c.ID}, q.checkWindow(window)
}

// environmentRead is a read of the scores of one environment: its transaction, the text rules of its project and its
// score fields.
type environmentRead struct {
	tx       db.TenantTx
	env      db.Environment
	settings ScoringSettingsRow
	fields   fieldIndex
	// hiddenAuthors are the end users whose own scores are not shown.
	hiddenAuthors []string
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
		authors, err := hiddenAuthors(ctx, tx, env)
		if err != nil {
			return err
		}
		return fn(ctx, environmentRead{tx: tx, env: env, settings: settings, fields: fields, hiddenAuthors: authors})
	})
}

// ListScores returns a page of the scores of an environment. A page ends early when its texts are large.
func (s *Service) ListScores(ctx context.Context, c tenant.Context, projectID, environmentID string, q ScoreQuery) (out ScorePage, err error) {
	err = s.read(ctx, c, projectID, environmentID, func(ctx context.Context, r environmentRead) error {
		page, err := q.resolve(r.env.EnvironmentID, r.settings.Now)
		if err != nil {
			return err
		}
		keys, err := readKeys(ctx, r, q, page)
		if err != nil {
			return err
		}
		n := pageSize(keys, q.Limit)
		rows, err := pageScores(ctx, r.tx, r.env, slicesx.Map(keys[:n], func(k pageKey) string { return k.ID }))
		if err != nil {
			return err
		}
		out = ScorePage{ScoreWindow: page.ScoreWindow, Items: slicesx.Map(rows, func(row Score) ScoreView {
			return viewOf(row, r.fields.byID[row.ConfigID], r.settings.TextAfter)
		})}
		if n < len(keys) {
			out.NextCursor = new(pagecursor.Encode(pageCursor{
				From: page.From, To: page.To, At: keys[n-1].CreatedAt, ID: keys[n-1].ID, Filters: q.filters(r.env.EnvironmentID),
			}))
		}
		if err := nameAuthors(ctx, r.tx, r.env.TenantID, out.Items); err != nil {
			return err
		}
		// The read of one target is shown beside it, which needs nothing more about it.
		if q.oneTarget() {
			return nil
		}
		return s.describeTraces(ctx, r, out.Items)
	})
	return out, err
}

// describeTraces gives each score of a page what its trace says, in one read for all of them.
func (s *Service) describeTraces(ctx context.Context, r environmentRead, scores []ScoreView) error {
	if s.turns == nil || len(scores) == 0 {
		return nil
	}
	var ids []string
	for _, v := range scores {
		if v.Score.TraceID != nil {
			ids = append(ids, *v.Score.TraceID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	turns, err := s.turns.TraceTurns(ctx, r.tx, r.env, slices.Compact(ids))
	if err != nil {
		return err
	}
	for i := range scores {
		scores[i].Turn = turns[ptrx.Or(scores[i].Score.TraceID)]
	}
	return nil
}

// readKeys reads the keys of one row more than the page, newest first. The score of a trace is read from the ledger
// retention of the environment; the score of a conversation while the conversation has a turn, however old it is.
func readKeys(ctx context.Context, r environmentRead, q ScoreQuery, page pageRead) ([]pageKey, error) {
	if q.oneTarget() {
		return readTargetKeys(ctx, r, q, page)
	}
	held, err := heldConversations(ctx, r.tx, r.env)
	if err != nil {
		return nil, err
	}
	return currentScoreKeys(ctx, r.tx, ListCurrentScoreKeysParams{
		HeldConversations: held,
		TenantID:          r.env.TenantID, ProjectID: r.env.ProjectID, EnvironmentID: r.env.EnvironmentID, FromTime: page.From, FloorTime: r.env.ReceivedFrom(), Bounded: r.env.Floor != nil,
		BeforeAt: page.beforeAt, BeforeID: page.beforeID, ConfigID: ptrx.NilIfZero(q.FieldID),
		Source: ptrx.NilIfZero(q.Source), Author: ptrx.NilIfZero(q.Author), MinValue: q.MinValue, MaxValue: q.MaxValue,
		PageLimit: wire.Int32(q.Limit + 1), HiddenAuthors: r.hiddenAuthors,
	})
}

// readTargetKeys is readKeys for one trace or one conversation. The scores of a trace are read from the retention floor;
// those of a conversation stay while it has a turn, however old they are.
func readTargetKeys(ctx context.Context, r environmentRead, q ScoreQuery, page pageRead) ([]pageKey, error) {
	from := r.env.RaiseToFloor(page.From)
	if q.ConversationRef != "" {
		visible, err := visibleRefs(ctx, r.tx, r.env, []string{q.ConversationRef})
		if err != nil || len(visible) == 0 {
			return nil, err
		}
		held, err := heldConversations(ctx, r.tx, r.env)
		if err != nil || slices.Contains(held, q.ConversationRef) {
			return nil, err
		}
		from = page.From
	} else {
		hidden, err := hiddenTraces(ctx, r.tx, r.env, []string{q.TraceID})
		if err != nil || len(hidden) > 0 {
			return nil, err
		}
	}
	p := ListTargetScoreKeysParams{
		TraceID: q.TraceID, ConversationRef: q.ConversationRef, History: q.IncludeHistory, PageLimit: wire.Int32(q.Limit + 1),
	}
	p.TenantID, p.ProjectID, p.EnvironmentID = r.env.TenantID, r.env.ProjectID, r.env.EnvironmentID
	p.FromTime, p.BeforeAt, p.BeforeID = from, page.beforeAt, page.beforeID
	p.ConfigID, p.Source, p.Author = ptrx.NilIfZero(q.FieldID), ptrx.NilIfZero(q.Source), ptrx.NilIfZero(q.Author)
	p.MinValue, p.MaxValue, p.HiddenAuthors = q.MinValue, q.MaxValue, r.hiddenAuthors
	return targetScoreKeys(ctx, r.tx, p)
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
		held, err := heldConversations(ctx, r.tx, r.env)
		if err != nil {
			return err
		}
		hidden, err := windowHidden(ctx, r.tx, HiddenWindowConversationsParams{
			TenantID: r.env.TenantID, ProjectID: r.env.ProjectID, EnvironmentID: r.env.EnvironmentID,
			FromTime: window.From, ToTime: window.To, FloorTime: r.env.ReceivedFrom(),
		})
		if err != nil {
			return err
		}
		rows, err := readDays(ctx, r.tx, ScoreDaysParams{
			TenantID: r.env.TenantID, ProjectID: r.env.ProjectID, EnvironmentID: r.env.EnvironmentID,
			FromTime: window.From, ToTime: window.To, FloorTime: r.env.ReceivedFrom(), HiddenAuthors: r.hiddenAuthors, HiddenConversations: append(hidden, held...),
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
