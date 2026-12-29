package evals

import (
	"context"
	"errors"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// A read of the scores of a trace or a turn returns at most maxTraceScores of them, and stops once their text
// reaches maxTraceScoreText bytes.
const (
	maxTraceScores    = 200
	maxTraceScoreText = 256 << 10
)

// TraceScores is the current scores of one trace, newest first, as a reader of the environment may see them, in the
// transaction of the caller. A trace with a pending erasure has none.
func (s *Service) TraceScores(ctx context.Context, tx db.TenantTx, env db.Environment, traceID string) (scoring.List, error) {
	lists, err := s.TracesScores(ctx, tx, env, []string{traceID}, nil)
	return lists[traceID], err
}

// TracesScores is TraceScores of each of these traces, by trace id. Every trace given has a list. With byPerson, only
// the scores that user gave.
func (s *Service) TracesScores(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string, byPerson *string) (map[string]scoring.List, error) {
	return tracesScores(ctx, tx, env, traceIDs, byPerson, nil)
}

// AnswerScores is TracesScores with only the scores of the whole answer: of the trace, or of the span of one of these
// turns. None is of a step or an item.
func (s *Service) AnswerScores(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs, turnRefs []string) (map[string]scoring.List, error) {
	return tracesScores(ctx, tx, env, traceIDs, nil, turnRefs)
}

// AnswerValues is the current scores of these traces without their texts, in the order of the fields. A trace with a
// pending erasure has none.
func (s *Service) AnswerValues(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs, turnRefs []string) ([]scoring.AnswerValue, error) {
	visibleIDs, err := unhidden(ctx, tx, env, traceIDs)
	if err != nil || len(visibleIDs) == 0 {
		return nil, err
	}
	rows, err := readAnswerValues(ctx, tx, env, visibleIDs, turnRefs)
	if err != nil {
		return nil, err
	}
	fields, err := list(ctx, tx, env.TenantID, env.ProjectID, true)
	if err != nil {
		return nil, err
	}
	return namedValues(rows, fields), nil
}

// namedValues names each value by its field and puts them in the order of the fields.
func namedValues(rows []AnswerScoreValuesRow, fields []ScoreConfig) []scoring.AnswerValue {
	byField := make(map[string][]AnswerScoreValuesRow, len(fields))
	for _, r := range rows {
		byField[r.ConfigID] = append(byField[r.ConfigID], r)
	}
	out := make([]scoring.AnswerValue, 0, len(rows))
	for _, f := range fields {
		for _, r := range byField[f.ID] {
			out = append(out, scoring.AnswerValue{
				TraceID: r.TraceID, FieldID: f.ID, Field: f.Name, ValueType: f.ValueType, Source: r.Source, Value: r.ValueNum,
				Judge: r.Judge, OfStep: r.OfStep,
			})
		}
	}
	return out
}

// unhidden is the traces that no pending erasure hides, each once: turns that share a trace name it again, and a
// trace read twice would give its scores twice.
func unhidden(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) ([]string, error) {
	hidden, err := hiddenTraces(ctx, tx, env, traceIDs)
	if err != nil {
		return nil, err
	}
	visible := slices.DeleteFunc(slices.Clone(traceIDs), func(id string) bool { return slices.Contains(hidden, id) })
	slices.Sort(visible)
	return slices.Compact(visible), nil
}

func tracesScores(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string, byPerson *string,
	turnRefs []string,
) (map[string]scoring.List, error) {
	out := make(map[string]scoring.List, len(traceIDs))
	for _, id := range traceIDs {
		out[id] = scoring.List{Items: []scoring.ScoreBody{}}
	}
	visibleIDs, err := unhidden(ctx, tx, env, traceIDs)
	if err != nil || len(visibleIDs) == 0 {
		return out, err
	}
	found, err := newestTraceScores(ctx, tx, env, visibleIDs, byPerson, turnRefs, maxTraceScores, maxTraceScoreText)
	if err != nil || len(found) == 0 {
		return out, err
	}
	views, err := scoreViews(ctx, tx, env, found)
	if err != nil {
		return out, err
	}
	for _, v := range views {
		id := ptrx.Or(v.Score.TraceID)
		list := out[id]
		list.Items = append(list.Items, toScoreBody(v))
		list.Truncated = found[id].truncated
		out[id] = list
	}
	return out, nil
}

// scoreViews is the scores found as a reader sees them, with their fields and authors, trace by trace.
func scoreViews(ctx context.Context, tx db.TenantTx, env db.Environment, found map[string]tracedScores) ([]ScoreView, error) {
	settings, err := loadSettings(ctx, tx, env.TenantID, env.ProjectID)
	if err != nil {
		return nil, err
	}
	fields, err := loadFields(ctx, tx, env.TenantID, env.ProjectID)
	if err != nil {
		return nil, err
	}
	var views []ScoreView
	for _, t := range found {
		for _, row := range t.scores {
			views = append(views, ScoreView{
				Score: visible(row, settings.TextAfter), Field: fields.byID[row.ConfigID], TextExpired: textExpired(row, settings.TextAfter),
			})
		}
	}
	return views, nameAuthors(ctx, tx, env.TenantID, views)
}

// nameAuthors sets the name of the person behind each score of a person.
func nameAuthors(ctx context.Context, tx db.TenantTx, tenantID string, views []ScoreView) error {
	var ids []string
	for _, v := range views {
		if v.Score.Source == SourceHuman {
			ids = append(ids, v.Score.AuthorKey)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	names, err := namesOfMembers(ctx, tx, tenantID, ids)
	if err != nil {
		return err
	}
	for i := range views {
		if name, ok := names[views[i].Score.AuthorKey]; ok && views[i].Score.Source == SourceHuman {
			views[i].AuthorName = shownName(name)
		}
	}
	return nil
}

// MatchingTraces returns the ids of the traces that hold a score of the filter, among the given ones when among is not
// nil. It reads at most limit scores (0: all of them); complete is false when there are more, and then it returns no ids. Traces with a pending erasure never match.
func (s *Service) MatchingTraces(ctx context.Context, tx db.TenantTx, env db.Environment, f scoring.Filter, among []string, limit int) (ids []string, complete bool, err error) {
	if err := s.CheckFilter(ctx, tx, env, f); err != nil {
		return nil, false, err
	}
	maxRows := wire.Int32(0)
	if limit > 0 {
		maxRows = wire.Int32(limit + 1)
	}
	rows, err := scoredTraceIDs(ctx, tx, env, f, among, maxRows)
	if err != nil {
		return nil, false, err
	}
	if limit > 0 && len(rows) > limit {
		return nil, false, nil
	}
	return slicesx.Distinct(rows, slicesx.Self), true, nil
}

// CheckFilter is VALIDATION for a filter on a field of conversations, which scores no trace. A field the project does not
// have filters everything out, as any field with no score.
func (s *Service) CheckFilter(ctx context.Context, tx db.TenantTx, env db.Environment, f scoring.Filter) error {
	field, err := find(ctx, tx, env.TenantID, env.ProjectID, f.FieldID)
	if apiErr, ok := errors.AsType[*apierr.Error](err); ok && apiErr.Code == apierr.NotFound {
		return nil
	}
	if err == nil && field.AppliesTo == AppliesConversation {
		return apierr.NewInvalid("the field "+field.Name+" scores a whole conversation: filter on a field of an answer", "scoreFieldId")
	}
	return err
}
