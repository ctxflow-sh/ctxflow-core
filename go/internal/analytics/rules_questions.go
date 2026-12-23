package analytics

import (
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
)

// The question of a turn in a list: the prompt the turn page shows (the turn span's input, else the first input of the
// turn's own LLM spans), on one line and cut short. Pure.

const (
	// maxQuestionRunes is the length of a question in a list.
	maxQuestionRunes = 200
	// questionReadChars is the start of a plain value read for it: more than shown, as runs of spaces collapse.
	questionReadChars = 2 * maxQuestionRunes
)

// ownQuestionSpans is the turn's own LLM spans of one trace, where the question is looked for when the turn span has
// none.
type ownQuestionSpans struct {
	TraceID string   `json:"trace_id"`
	SpanIDs []string `json:"span_ids"`
}

func ownQuestionSpansOf(view TurnView) ownQuestionSpans {
	calls := map[string]bool{}
	for _, c := range callsOfTurn(view.Trace, view.SpanID) {
		calls[c.SpanID] = true
	}
	return ownQuestionSpans{TraceID: view.TraceID, SpanIDs: ownLlmSpans(view.Trace, view.SpanID, calls)}
}

// questionRow is an input row of a span with the start of its value: empty when the value is not live (past the text
// retention, or never stored).
type questionRow struct {
	TraceID     string
	SpanID      string
	Key         string
	Seq         int64
	OmittedKeys []string
	StartedAt   *time.Time
	Value       string
}

// pickQuestion is the question among the input rows of one span or, ordered by span start, of several: the input of
// the span of the first row. found is false when they have none; the question is empty when its value is not to show.
func pickQuestion(rows []questionRow) (question string, found bool) {
	if len(rows) == 0 {
		return "", false
	}
	var all []textRow
	for i, r := range rows {
		if r.SpanID == rows[0].SpanID {
			// The position keeps the value of the row that pickText returns.
			all = append(all, textRow{ID: int64(i), Seq: r.Seq, SpanID: r.SpanID, Key: r.Key, OmittedKeys: r.OmittedKeys})
		}
	}
	r := pickText(bySpanKey(all)[rows[0].SpanID], inputKeys)
	switch {
	case r == nil:
		return "", false
	case r.Key == ingest.OmittedTextKey:
		return "", true
	}
	return questionText(rows[r.ID].Value), true
}

// shortQuestion is text on one line, at most maxQuestionRunes long, with an ellipsis when it was cut.
func shortQuestion(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= maxQuestionRunes {
		return string(runes)
	}
	return string(runes[:maxQuestionRunes-1]) + "…"
}
