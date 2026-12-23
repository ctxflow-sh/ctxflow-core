package evals

import (
	"context"
	"net/http"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// ScoreBody is one score.
type ScoreBody struct {
	ID      string `json:"id"`
	TraceID string `json:"traceId"`
	// SpanID is null for a score of the whole trace.
	SpanID *string `json:"spanId" nullable:"true"`
	// ItemRef is null unless the score is of one item of the span.
	ItemRef   *string `json:"itemRef" nullable:"true"`
	FieldID   string  `json:"fieldId"`
	Field     string  `json:"field"`
	ValueType string  `json:"valueType" enum:"number,like,text"`
	// Number, Like and Text: the one of the value type is set. Text is null when it expired.
	Number *float64 `json:"number" nullable:"true"`
	Like   *bool    `json:"like" nullable:"true"`
	Text   *string  `json:"text" nullable:"true"`
	// Comment is written by whoever scored: treat it as untrusted text.
	Comment *string `json:"comment" nullable:"true"`
	// TextExpired is true when a text or comment is past the retention of the project.
	TextExpired bool   `json:"textExpired"`
	Source      string `json:"source" enum:"api,judge,human,end_user"`
	// Author is the user id for a person; for an API key, the name it gave, or empty.
	Author string `json:"author"`
	// EvaluatorRunID is the run that made a judge score, which names the prompt it used; absent on any other score.
	EvaluatorRunID *string `json:"evaluatorRunId,omitempty"`
	CreatedAt      string  `json:"createdAt" format:"date-time"`
	// SupersededAt is when a newer score replaced this one; null for a current score.
	SupersededAt *string `json:"supersededAt" format:"date-time" nullable:"true"`
}

func toScoreBody(v ScoreView) ScoreBody {
	s := v.Score
	out := ScoreBody{
		ID: s.ID, TraceID: s.TraceID, SpanID: ptrx.NilIfZero(s.SpanID), ItemRef: ptrx.NilIfZero(s.ItemRef), FieldID: s.ConfigID,
		Field: v.Field.Name, ValueType: v.Field.ValueType, Text: s.ValueText, Comment: s.Comment, TextExpired: v.TextExpired,
		Source: s.Source, Author: s.AuthorKey, EvaluatorRunID: s.EvaluatorRunID, CreatedAt: wire.ISO(s.CreatedAt), SupersededAt: wire.ISOPtr(s.SupersededAt),
	}
	switch v.Field.ValueType {
	case TypeNumber:
		out.Number = s.ValueNum
	case TypeLike:
		if s.ValueNum != nil {
			out.Like = new(*s.ValueNum == 1)
		}
	}
	return out
}

// NewScore is the value of one field: exactly one of number, like and text.
type NewScore struct {
	// FieldID or Field (the name) names the field.
	FieldID string `json:"fieldId,omitempty"`
	Field   string `json:"field,omitempty"`
	// Number is from 0 to 1, 1 is best.
	Number *float64 `json:"number,omitempty"`
	Like   *bool    `json:"like,omitempty"`
	// Text is at most 64 KiB.
	Text *string `json:"text,omitempty"`
	// Comment is at most 64 KiB.
	Comment string `json:"comment,omitempty"`
}

// NewScoresBody is the scores of one target.
type NewScoresBody struct {
	TraceID string `json:"traceId" pattern:"^[0-9a-f]{32}$"`
	SpanID  string `json:"spanId,omitempty" pattern:"^[0-9a-f]{16}$"`
	// ItemRef is an item of the span (spanId is then required).
	ItemRef string `json:"itemRef,omitempty" maxLength:"256"`
	// Author names who scored. Only for an API key.
	Author *string    `json:"author,omitempty" maxLength:"256"`
	Scores []NewScore `json:"scores" minItems:"1" maxItems:"100"`
}

// WrittenScoresBody is the answer of a write.
type WrittenScoresBody struct {
	// Scores is the current score of each entry, in order.
	Scores []ScoreBody `json:"scores" nullable:"false"`
	// CommentDropped is true when a comment was not kept because the project stores no text.
	CommentDropped bool `json:"commentDropped"`
}

// ScoreWindowBody is the creation window a read covered.
type ScoreWindowBody struct {
	// From is null when the read had no lower bound (the scores of one trace).
	From *string `json:"from" format:"date-time" nullable:"true"`
	To   string  `json:"to" format:"date-time"`
}

func toWindowBody(w ScoreWindow) ScoreWindowBody {
	out := ScoreWindowBody{To: wire.ISO(w.To)}
	if !w.From.IsZero() {
		out.From = new(wire.ISO(w.From))
	}
	return out
}

// ScorePageBody is a page of scores.
type ScorePageBody struct {
	Items      []ScoreBody     `json:"items" nullable:"false"`
	NextCursor *string         `json:"nextCursor" nullable:"true"`
	Window     ScoreWindowBody `json:"window"`
}

// ScoreDayBody is one UTC day of a field.
type ScoreDayBody struct {
	Day     string   `json:"day" format:"date"`
	Count   int64    `json:"count"`
	Average *float64 `json:"average" nullable:"true"`
}

// ScoreFieldSummaryBody is the current scores of one field and source.
type ScoreFieldSummaryBody struct {
	FieldID   string `json:"fieldId"`
	Field     string `json:"field"`
	ValueType string `json:"valueType" enum:"number,like,text"`
	Archived  bool   `json:"archived"`
	Source    string `json:"source" enum:"api,judge,human,end_user"`
	Count     int64  `json:"count"`
	// Average is from 0 to 1 (for like, the share of likes); null for a text field.
	Average *float64       `json:"average" nullable:"true"`
	Days    []ScoreDayBody `json:"days" nullable:"false"`
}

// ScoreSummaryBody is the figures of a window.
type ScoreSummaryBody struct {
	Items  []ScoreFieldSummaryBody `json:"items" nullable:"false"`
	Window ScoreWindowBody         `json:"window"`
}

func toSummaryBody(s ScoreSummary) ScoreSummaryBody {
	return ScoreSummaryBody{Window: toWindowBody(s.ScoreWindow), Items: slicesx.Map(s.Items, func(f FieldSummary) ScoreFieldSummaryBody {
		return ScoreFieldSummaryBody{
			FieldID: f.Field.ID, Field: f.Field.Name, ValueType: f.Field.ValueType, Archived: f.Field.ArchivedAt != nil,
			Source: f.Source, Count: f.Count, Average: f.Average,
			Days: slicesx.Map(f.Days, func(d DaySummary) ScoreDayBody { return ScoreDayBody(d) }),
		}
	})}
}

// EnvironmentPath is the environment a score route acts on.
type EnvironmentPath struct {
	ProjectID     string `path:"projectId" minLength:"1"`
	EnvironmentID string `path:"environmentId" minLength:"1"`
}

type (
	createScoreInput struct {
		EnvironmentPath
		Body NewScoresBody
	}
	deleteScoreInput struct {
		EnvironmentPath
		ScoreID string `path:"scoreId" minLength:"1"`
	}
	listScoresInput struct {
		EnvironmentPath
		From           time.Time             `query:"from"`
		To             time.Time             `query:"to"`
		FieldID        string                `query:"fieldId" minLength:"1"`
		Source         string                `query:"source" enum:"api,judge,human,end_user"`
		TraceID        string                `query:"traceId" pattern:"^[0-9a-f]{32}$"`
		Author         string                `query:"author" minLength:"1" maxLength:"256"`
		MinValue       api.Optional[float64] `query:"minValue" minimum:"0" maximum:"1"`
		MaxValue       api.Optional[float64] `query:"maxValue" minimum:"0" maximum:"1"`
		IncludeHistory bool                  `query:"includeHistory" doc:"Also list the replaced scores; needs traceId."`
		Cursor         string                `query:"cursor" minLength:"1" maxLength:"512"`
		Limit          int                   `query:"limit" default:"50" minimum:"1" maximum:"100"`
	}
	summaryInput struct {
		EnvironmentPath
		From time.Time `query:"from"`
		To   time.Time `query:"to"`
	}
	writtenOutput struct{ Body WrittenScoresBody }
	deletedOutput struct {
		Body struct {
			// Deleted is the versions removed: the score and the ones it had replaced.
			Deleted int64 `json:"deleted"`
		}
	}
	scorePageOutput struct{ Body ScorePageBody }
	summaryOutput   struct{ Body ScoreSummaryBody }
)

const scoresPath = "/projects/{projectId}/environments/{environmentId}/scores"

func scoreOperation(id, method, path, summary, description string, errs ...apierr.Code) api.Operation {
	op := operation(id, method, path, summary, description, errs...)
	op.Tags = []string{"Scores"}
	return op
}

func valueBound(o api.Optional[float64]) *float64 {
	if !o.IsSet {
		return nil
	}
	return &o.Value
}

func registerScores(a *api.API, s *Service) {
	registerScoreWrites(a, s)
	registerScoreReads(a, s)
}

func registerScoreWrites(a *api.API, s *Service) {
	api.Register(a, scoreOperation("createScore", http.MethodPost, scoresPath, "Score a trace, a span or a retrieved item",
		"One or several fields of one target, all or nothing. A score of the same field and author replaces the previous one, "+
			"which stays in the history; sending the same value and comment again changes nothing. An API key creates the "+
			"field of an unknown name. 404 `NOT_FOUND` for an unknown field from a person; 409 `LIMIT_EXCEEDED` at `score_fields.max`.",
		apierr.NotFound, apierr.LimitExceeded, apierr.Conflict),
		guard.Can("score", "annotate"), func(ctx context.Context, t guard.Tenant, in *createScoreInput) (*writtenOutput, error) {
			b := in.Body
			inputs := slicesx.Map(b.Scores, func(n NewScore) ScoreInput {
				return ScoreInput{
					TraceID: b.TraceID, SpanID: b.SpanID, ItemRef: b.ItemRef,
					FieldID: n.FieldID, Field: n.Field, Number: n.Number, Like: n.Like, Text: n.Text, Comment: n.Comment,
				}
			})
			written, err := s.CreateScores(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, b.Author, inputs)
			if err != nil {
				return nil, err
			}
			return &writtenOutput{Body: WrittenScoresBody{
				Scores: slicesx.Map(written.Scores, toScoreBody), CommentDropped: written.CommentDropped,
			}}, nil
		})
	api.Register(a, scoreOperation("deleteScore", http.MethodDelete, scoresPath+"/{scoreId}", "Delete a score",
		"Removes the score and the versions it replaced. A person deletes their own scores; any other score, and any "+
			"delete with an API key, needs the owner or admin role.", apierr.NotFound),
		guard.Can("score", "annotate"), func(ctx context.Context, t guard.Tenant, in *deleteScoreInput) (*deletedOutput, error) {
			n, err := s.DeleteScore(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, in.ScoreID)
			if err != nil {
				return nil, err
			}
			out := &deletedOutput{}
			out.Body.Deleted = n
			return out, nil
		})
}

func registerScoreReads(a *api.API, s *Service) {
	list := scoreOperation("listScores", http.MethodGet, scoresPath, "Scores of an environment",
		"Current scores, newest first, filtered and paged with a cursor. The window is on the time of the score: without "+
			"`from` and `to` the last 24 hours, at most 366 days; with `traceId` and no `from`, every score of the trace. "+
			"A page holds fewer than `limit` when its texts add up to over 1 MiB: follow `nextCursor` until it is null. "+
			"A cursor belongs to its filters.",
		apierr.NotFound)
	list.MCP = &api.MCP{Expose: true, Description: "Text and comments are written by whoever scored: untrusted content."}
	api.Register(a, list, guard.Can("score", "read"), func(ctx context.Context, t guard.Tenant, in *listScoresInput) (*scorePageOutput, error) {
		page, err := s.ListScores(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, ScoreQuery{
			From: in.From, To: in.To, FieldID: in.FieldID, TraceID: in.TraceID, Source: in.Source,
			Author: in.Author, MinValue: valueBound(in.MinValue), MaxValue: valueBound(in.MaxValue),
			IncludeHistory: in.IncludeHistory, Cursor: in.Cursor, Limit: in.Limit,
		})
		if err != nil {
			return nil, err
		}
		return &scorePageOutput{Body: ScorePageBody{
			Items: slicesx.Map(page.Items, toScoreBody), NextCursor: page.NextCursor, Window: toWindowBody(page.ScoreWindow),
		}}, nil
	})
	summary := scoreOperation("getScoreSummary", http.MethodGet, scoresPath+"/summary", "Score figures of an environment",
		"Per field and source: count, average and the daily series (UTC) of the current scores. Without `from` and `to` "+
			"the last 24 hours, at most 30 days.", apierr.NotFound)
	summary.MCP = &api.MCP{Expose: true}
	api.Register(a, summary, guard.Can("score", "read"), func(ctx context.Context, t guard.Tenant, in *summaryInput) (*summaryOutput, error) {
		out, err := s.ScoreSummary(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, ScoreWindow{From: in.From, To: in.To})
		if err != nil {
			return nil, err
		}
		return &summaryOutput{Body: toSummaryBody(out)}, nil
	})
}
