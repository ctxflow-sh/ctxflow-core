package evals

import (
	"context"
	"errors"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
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
	out := scoring.List{Items: []scoring.ScoreBody{}}
	hidden, err := hiddenTraces(ctx, tx, env, []string{traceID})
	if err != nil || len(hidden) > 0 {
		return out, err
	}
	rows, truncated, err := newestTraceScores(ctx, tx, env, traceID, maxTraceScores, maxTraceScoreText)
	if err != nil || len(rows) == 0 {
		return out, err
	}
	out.Truncated = truncated
	settings, err := loadSettings(ctx, tx, env.TenantID, env.ProjectID)
	if err != nil {
		return out, err
	}
	fields, err := loadFields(ctx, tx, env.TenantID, env.ProjectID)
	if err != nil {
		return out, err
	}
	views := slicesx.Map(rows, func(row Score) ScoreView {
		return ScoreView{
			Score: visible(row, settings.TextAfter), Field: fields.byID[row.ConfigID],
			TextExpired: textExpired(row, settings.TextAfter),
		}
	})
	if err := nameAuthors(ctx, tx, env.TenantID, views); err != nil {
		return out, err
	}
	out.Items = slicesx.Map(views, toScoreBody)
	return out, nil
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
	return slicesx.Distinct(rows, func(id string) string { return id }), true, nil
}

// CheckFilter is VALIDATION for a filter on a field of conversations, which scores no trace. A field the project does not
// have filters everything out, as any field with no score.
func (s *Service) CheckFilter(ctx context.Context, tx db.TenantTx, env db.Environment, f scoring.Filter) error {
	field, err := find(ctx, tx, env.TenantID, env.ProjectID, f.FieldID)
	if apiErr, ok := errors.AsType[*apierr.Error](err); ok && apiErr.Code == apierr.NotFound {
		return nil
	}
	if err == nil && field.AppliesTo == AppliesConversation {
		return invalidAt("the field "+field.Name+" scores a whole conversation: filter on a field of an answer", "scoreFieldId")
	}
	return err
}
