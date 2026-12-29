package export

import (
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// ScorePosition is where a page of scores ends: those of traces are read by trace, time and id, and after them those of
// conversations by conversation, time and id. The zero value is the start.
type ScorePosition struct {
	Conversations bool
	// Ref is the trace id, or the conversation ref.
	Ref       string
	CreatedAt time.Time
	ID        string
}

// ScoreFieldLine is one score field of the project, archived ones too.
type ScoreFieldLine struct {
	Type        string  `json:"type"`
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	ValueType   string  `json:"value_type"`
	AppliesTo   string  `json:"applies_to"`
	Description string  `json:"description"`
	Position    int32   `json:"position"`
	Annotatable bool    `json:"annotatable"`
	CreatedBy   *string `json:"created_by"`
	CreatedAt   string  `json:"created_at"`
	ArchivedAt  *string `json:"archived_at"`
}

// ScoreLine is one version of a score. It names a trace or a conversation; a score of a whole trace has no span id. Number and like values are value_num
// (like is 1, dislike is 0). value_text and comment are null once they expired, and text_expired_at says when.
type ScoreLine struct {
	Type           string   `json:"type"`
	EnvironmentID  string   `json:"environment_id"`
	ID             string   `json:"id"`
	FieldID        string   `json:"field_id"`
	TraceID        *string  `json:"trace_id"`
	SpanID         *string  `json:"span_id"`
	ItemRef        *string  `json:"item_ref"`
	ValueNum       *float64 `json:"value_num"`
	ValueText      *string  `json:"value_text"`
	Comment        *string  `json:"comment"`
	Source         string   `json:"source"`
	Author         string   `json:"author"`
	EvaluatorRunID *string  `json:"evaluator_run_id"`
	CreatedAt      string   `json:"created_at"`
	SupersededAt   *string  `json:"superseded_at"`
	TextExpiredAt  *string  `json:"text_expired_at"`
	// ConversationRef is last, as in the columns.
	ConversationRef *string `json:"conversation_ref"`
}

// scoreLine maps a score to its line, as it was at the cut: a replacement made later does not show. A text past the text
// retention reads as expired as of the read, before the sweep deletes it.
func scoreLine(r ScoresAfterRow, cut time.Time) ScoreLine {
	line := ScoreLine{
		Type: "score", EnvironmentID: r.EnvironmentID, ID: r.ID, FieldID: r.ConfigID, TraceID: r.TraceID,
		SpanID: ptrx.NilIfZero(r.SpanID), ItemRef: ptrx.NilIfZero(r.ItemRef), ValueNum: r.ValueNum, ValueText: r.ValueText,
		Comment: r.Comment, Source: r.Source, Author: r.AuthorKey, EvaluatorRunID: r.EvaluatorRunID,
		CreatedAt: wire.ISO(r.CreatedAt), TextExpiredAt: wire.ISOPtr(r.TextExpiredAt), ConversationRef: r.ConversationRef,
	}
	if r.SupersededAt != nil && !r.SupersededAt.After(cut) {
		line.SupersededAt = wire.ISOPtr(r.SupersededAt)
	}
	if r.Expiring {
		line.ValueText, line.Comment, line.TextExpiredAt = nil, nil, wire.ISOPtr(&r.ReadAt.Time)
	}
	return line
}

// ScoreFieldColumns is the CSV header of `type=score_fields`: the fields of a score field line, in order.
var ScoreFieldColumns = []string{
	"id", "name", "value_type", "description", "position", "annotatable", "created_by", "created_at", "archived_at",
	"applies_to",
}

// ScoreColumns is the CSV header of `type=scores`: the fields of a score line, in order.
var ScoreColumns = []string{
	"environment_id", "id", "field_id", "trace_id", "span_id", "item_ref", "value_num", "value_text", "comment", "source",
	"author", "evaluator_run_id", "created_at", "superseded_at", "text_expired_at", "conversation_ref",
}

// ScoreFieldCells are the CSV values of a score field line, in ScoreFieldColumns order.
func ScoreFieldCells(l ScoreFieldLine) []any {
	return []any{l.ID, l.Name, l.ValueType, l.Description, l.Position, l.Annotatable, l.CreatedBy, l.CreatedAt, l.ArchivedAt, l.AppliesTo}
}

// ScoreCells are the CSV values of a score line, in ScoreColumns order.
func ScoreCells(l ScoreLine) []any {
	return []any{
		l.EnvironmentID, l.ID, l.FieldID, l.TraceID, l.SpanID, l.ItemRef, l.ValueNum, l.ValueText, l.Comment, l.Source,
		l.Author, l.EvaluatorRunID, l.CreatedAt, l.SupersededAt, l.TextExpiredAt, l.ConversationRef,
	}
}
