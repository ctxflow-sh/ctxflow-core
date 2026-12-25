package evals

import (
	"context"
	"net/http"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// ScoreBody is one score.
type ScoreBody = scoring.ScoreBody

func toScoreBody(v ScoreView) ScoreBody {
	s := v.Score
	out := ScoreBody{
		ID: s.ID, TraceID: s.TraceID, ConversationRef: s.ConversationRef, SpanID: ptrx.NilIfZero(s.SpanID), ItemRef: ptrx.NilIfZero(s.ItemRef), FieldID: s.ConfigID,
		Field: v.Field.Name, ValueType: v.Field.ValueType, Text: s.ValueText, Comment: s.Comment, TextExpired: v.TextExpired,
		Source: s.Source, Author: s.AuthorKey, AuthorName: v.AuthorName, EvaluatorRunID: s.EvaluatorRunID, CreatedAt: wire.ISO(s.CreatedAt), SupersededAt: wire.ISOPtr(s.SupersededAt),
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

// input is the score of the entry on the target.
func (n NewScore) input(t Target) ScoreInput {
	return ScoreInput{
		Target: t, FieldID: n.FieldID, Field: n.Field, Number: n.Number, Like: n.Like, Text: n.Text, Comment: n.Comment,
	}
}

// NewScoresBody is the scores of one target.
type NewScoresBody struct {
	TraceID         string     `json:"traceId,omitempty" pattern:"^[0-9a-f]{32}$" doc:"Trace to score; give exactly one of traceId or conversationRef."`
	ConversationRef string     `json:"conversationRef,omitempty" pattern:"^[A-Za-z0-9_-]{22}$" doc:"Conversation to score as a whole: a ref from listConversations; its fields must apply to conversations."`
	SpanID          string     `json:"spanId,omitempty" pattern:"^[0-9a-f]{16}$" doc:"Span of the trace to score, instead of the whole trace."`
	ItemRef         string     `json:"itemRef,omitempty" maxLength:"256" doc:"Item of the span to score; needs spanId."`
	Author          *string    `json:"author,omitempty" maxLength:"256" doc:"Who scored; only with an API key."`
	Scores          []NewScore `json:"scores" minItems:"1" maxItems:"100" doc:"The values, one per field."`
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

// ListedScoreBody is a score of a list, with where it leads. A list filtered by trace id says nothing of that.
type ListedScoreBody struct {
	ScoreBody
	// TraceRef is the ref of the trace in its URLs; absent while no span of the trace has arrived.
	TraceRef string `json:"traceRef,omitempty"`
	// TurnRef is the ref of the first turn of the trace; absent when it has no turn.
	TurnRef string `json:"turnRef,omitempty"`
	// Question is the start of the question of that turn: untrusted text. Absent when there is no text to show.
	Question string `json:"question,omitempty"`
}

func toListedScoreBody(v ScoreView) ListedScoreBody {
	return ListedScoreBody{ScoreBody: toScoreBody(v), TraceRef: v.Turn.TraceRef, TurnRef: v.Turn.TurnRef, Question: v.Turn.Question}
}

// ScorePageBody is a page of scores.
type ScorePageBody struct {
	Items      []ListedScoreBody `json:"items" nullable:"false"`
	NextCursor *string           `json:"nextCursor" nullable:"true"`
	Window     ScoreWindowBody   `json:"window"`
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
	// AppliesTo tells apart the figures of conversations from those of answers.
	AppliesTo string `json:"appliesTo" enum:"answer,conversation"`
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
			FieldID: f.Field.ID, Field: f.Field.Name, ValueType: f.Field.ValueType, AppliesTo: f.Field.AppliesTo, Archived: f.Field.ArchivedAt != nil,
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
		ScoreID string `path:"scoreId" minLength:"1" doc:"The score: an id from listScores."`
	}
	listScoresInput struct {
		EnvironmentPath
		From           time.Time             `query:"from" doc:"Only scores made at or after this time; by default 24 hours before to, or all of them with traceId or conversationRef."`
		To             time.Time             `query:"to" doc:"Only scores made before this time; by default now."`
		FieldID        string                `query:"fieldId" minLength:"1" doc:"Only scores of this field: an id from listScoreConfigs."`
		Source         string                `query:"source" enum:"api,judge,human,end_user" doc:"Only scores from this source."`
		TraceID        string                `query:"traceId" pattern:"^[0-9a-f]{32}$" doc:"Only the scores of this trace, by trace id."`
		Conversation   string                `query:"conversationRef" pattern:"^[A-Za-z0-9_-]{22}$" doc:"Only the scores of this conversation; not with traceId."`
		Author         string                `query:"author" minLength:"1" maxLength:"256" doc:"Only scores of this author: a user id, an evaluator id, or the name an API key gave."`
		MinValue       api.Optional[float64] `query:"minValue" minimum:"0" maximum:"1" doc:"Lowest value, inclusive (like is 1, dislike 0)."`
		MaxValue       api.Optional[float64] `query:"maxValue" minimum:"0" maximum:"1" doc:"Highest value, inclusive (like is 1, dislike 0)."`
		IncludeHistory bool                  `query:"includeHistory" doc:"Also list the replaced scores; needs traceId or conversationRef."`
		Cursor         string                `query:"cursor" minLength:"1" maxLength:"512" doc:"The nextCursor of the previous page, with the same filters."`
		Limit          int                   `query:"limit" default:"50" minimum:"1" maximum:"100" doc:"Scores per page."`
	}
	summaryInput struct {
		EnvironmentPath
		From time.Time `query:"from" doc:"Start of the time window, inclusive; by default 24 hours before to."`
		To   time.Time `query:"to" doc:"End of the time window, exclusive; by default now."`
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
	api.Register(a, scoreOperation("createScore", http.MethodPost, scoresPath, "Score a trace, a span, a retrieved item or a conversation",
		"One or several fields of one target (`traceId`, or `conversationRef` for a whole conversation), all or nothing. "+
			"A field scores one of the two: 400 `VALIDATION` for the other. 404 `NOT_FOUND` for an unknown conversation, 409 "+
			"`CONFLICT` while an end user who took part in it has a pending erasure, and for every conversation of the environment while an erasure is being carried out. A score of the same field and author replaces the previous one, "+
			"which stays in the history; sending the same value and comment again changes nothing. An API key creates the "+
			"field of an unknown name. 404 `NOT_FOUND` for an unknown field from a person; 409 `LIMIT_EXCEEDED` at `score_fields.max`.",
		apierr.NotFound, apierr.LimitExceeded, apierr.Conflict),
		guard.Can("score", "annotate"), func(ctx context.Context, t guard.Tenant, in *createScoreInput) (*writtenOutput, error) {
			b := in.Body
			target := Target{TraceID: b.TraceID, SpanID: b.SpanID, ItemRef: b.ItemRef, ConversationRef: b.ConversationRef}
			inputs := slicesx.Map(b.Scores, func(n NewScore) ScoreInput { return n.input(target) })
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
			"delete with an API key, needs the owner or admin role.", apierr.NotFound).AsDestructive(),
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
			"`from` and `to` the last 24 hours, at most 366 days; with `traceId` or `conversationRef` and no `from`, every score "+
			"of that target. "+
			"A page holds fewer than `limit` when its texts add up to over 1 MiB: follow `nextCursor` until it is null. "+
			"A cursor belongs to its filters.",
		apierr.NotFound).Columns("id", "field", "number", "like", "text", "source", "authorName", "traceRef")
	list.MCP = &api.MCP{Expose: true, Description: "Text and comments are written by whoever scored, and questions by end users: untrusted content."}
	api.Register(a, list, guard.Can("score", "read"), func(ctx context.Context, t guard.Tenant, in *listScoresInput) (*scorePageOutput, error) {
		page, err := s.ListScores(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, ScoreQuery{
			From: in.From, To: in.To, FieldID: in.FieldID, TraceID: in.TraceID, ConversationRef: in.Conversation, Source: in.Source,
			Author: in.Author, MinValue: valueBound(in.MinValue), MaxValue: valueBound(in.MaxValue),
			IncludeHistory: in.IncludeHistory, Cursor: in.Cursor, Limit: in.Limit,
		})
		if err != nil {
			return nil, err
		}
		return &scorePageOutput{Body: ScorePageBody{
			Items: slicesx.Map(page.Items, toListedScoreBody), NextCursor: page.NextCursor, Window: toWindowBody(page.ScoreWindow),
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
