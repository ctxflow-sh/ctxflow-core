// Package scoring holds the shapes of the scores that the readers of traces, turns and conversations share with the
// module that owns the score table: the filter of a list and the score on the wire.
package scoring

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// EmptyPageBudget is how long a list with a score filter keeps reading for its first item before it answers an empty
// page with a cursor.
const EmptyPageBudget = time.Second

// Filter keeps what holds a current score of one field, optionally of one source and in a range of values (like is 1,
// dislike 0). The zero value filters nothing.
type Filter struct {
	FieldID, Source string
	Min, Max        *float64
}

// Set reports whether the filter filters.
func (f Filter) Set() bool { return f.FieldID != "" }

// Params are the query parameters of the score filter of a list.
type Params struct {
	ScoreFieldID string                `query:"scoreFieldId" minLength:"1" maxLength:"256" doc:"Only what has a current score of this field (see the score fields of the project)."`
	ScoreSource  string                `query:"scoreSource" enum:"api,judge,human,end_user" doc:"Only scores of this source; needs scoreFieldId."`
	ScoreMin     api.Optional[float64] `query:"scoreMin" minimum:"0" maximum:"1" doc:"Lowest value, inclusive (like is 1, dislike 0); needs scoreFieldId."`
	ScoreMax     api.Optional[float64] `query:"scoreMax" minimum:"0" maximum:"1" doc:"Highest value, inclusive (like is 1, dislike 0); needs scoreFieldId."`
}

// Filter is the checked filter of the parameters; VALIDATION when a part of it has no field, or the field id cannot be
// stored.
func (p Params) Filter() (Filter, error) {
	f := Filter{FieldID: p.ScoreFieldID, Source: p.ScoreSource}
	if p.ScoreMin.IsSet {
		f.Min = &p.ScoreMin.Value
	}
	if p.ScoreMax.IsSet {
		f.Max = &p.ScoreMax.Value
	}
	switch {
	case !utf8.ValidString(f.FieldID) || strings.ContainsRune(f.FieldID, 0):
		return Filter{}, invalid("scoreFieldId", "must be valid UTF-8 text without U+0000")
	case !f.Set() && (f.Source != "" || f.Min != nil || f.Max != nil):
		return Filter{}, invalid("scoreFieldId", "a score filter needs scoreFieldId")
	}
	return f, nil
}

func invalid(field, message string) error {
	return apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{field}, Message: message}})
}

// Reader is what the reads of traces, turns and conversations need from the scores. The methods run in the
// transaction of the caller.
type Reader interface {
	// TraceScores is the current scores of one trace.
	TraceScores(ctx context.Context, tx db.TenantTx, env db.Environment, traceID string) (List, error)
	// TracesScores is TraceScores of many traces, by trace id, in a number of reads that does not depend on them.
	// With byPerson, only the scores that user gave: none for the empty id.
	TracesScores(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string, byPerson *string) (map[string]List, error)
	// AnswerScores is TracesScores with only the scores of the whole answer: of the trace, or of the span of one of
	// these turns. None is of a step or an item.
	AnswerScores(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs, turnRefs []string) (map[string]List, error)
	// AnswerValues is the current scores of these traces without their texts, in the order of the fields of the
	// project: those of the whole answers, as AnswerScores tells them, and those of their steps and items.
	AnswerValues(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs, turnRefs []string) ([]AnswerValue, error)
	// MatchingTraces is the ids of the traces that hold a score of the filter, among the given ones when among is not
	// nil. It reads at most limit scores (0: all); complete is false when there are more, and then no ids are given.
	MatchingTraces(ctx context.Context, tx db.TenantTx, env db.Environment, f Filter, among []string, limit int) (ids []string, complete bool, err error)
	// CheckFilter refuses a filter that no trace can pass by the kind of its field; MatchingTraces checks it too.
	CheckFilter(ctx context.Context, tx db.TenantTx, env db.Environment, f Filter) error
}

// AnswerValue is one current score of a trace, as the figures of a conversation count it.
type AnswerValue struct {
	TraceID, FieldID, Field, ValueType, Source string
	// Value is from 0 to 1 (like is 1); nil for a text.
	Value *float64
	// Judge is the evaluator of a judge score; empty for any other.
	Judge string
	// OfStep is true for the score of a step or an item inside the answer, not of the whole answer.
	OfStep bool
}

// TraceTurn is what a list of scores says of the trace of a score.
type TraceTurn struct {
	// TraceRef is the ref of the trace in its URLs; TurnRef that of its first turn, empty when it has none.
	TraceRef, TurnRef string
	// Question is the start of the question of that turn; empty when there is no text to show.
	Question string
}

// ScoreBody is one score.
type ScoreBody struct {
	ID string `json:"id"`
	// TraceID is null for the score of a conversation, ConversationRef for any other.
	TraceID         *string `json:"traceId" nullable:"true"`
	ConversationRef *string `json:"conversationRef" nullable:"true"`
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
	// AuthorName is the name of the person who scored; null for any other source, a former member or a person with no
	// name.
	AuthorName *string `json:"authorName" nullable:"true"`
	// EvaluatorRunID is the run that made a judge score, which names the prompt it used; absent on any other score.
	EvaluatorRunID *string `json:"evaluatorRunId,omitempty"`
	CreatedAt      string  `json:"createdAt" format:"date-time"`
	// SupersededAt is when a newer score replaced this one; null for a current score.
	SupersededAt *string `json:"supersededAt" format:"date-time" nullable:"true"`
}

// List is the current scores of one trace, newest first.
type List struct {
	Items []ScoreBody
	// Truncated is true when the trace has more scores than the list holds.
	Truncated bool
}
