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
	// questionReadChars is the start of a value read for it: more than shown, as runs of spaces collapse.
	questionReadChars = 2 * maxQuestionRunes
)

// questionSpans is the spans whose input can be the question of the first turn of a trace.
type questionSpans struct {
	root string
	own  []string
}

func questionSpansOf(view TurnView) questionSpans {
	calls := map[string]bool{}
	for _, c := range callsOfTurn(view.Trace, view.SpanID) {
		calls[c.SpanID] = true
	}
	return questionSpans{root: view.SpanID, own: ownLlmSpans(view.Trace, view.SpanID, calls)}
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

// pickQuestion is the question among the rows of one trace, ordered by span start; empty when there is none.
func pickQuestion(spans questionSpans, rows []questionRow) string {
	all := make([]textRow, len(rows))
	for i, r := range rows {
		// The position keeps the value of the row that pickText returns.
		all[i] = textRow{ID: int64(i), Seq: r.Seq, SpanID: r.SpanID, Key: r.Key, OmittedKeys: r.OmittedKeys}
	}
	bySpan := bySpanKey(all)
	value := func(r *textRow) string {
		if r == nil || r.Key == ingest.OmittedTextKey {
			return ""
		}
		return rows[r.ID].Value
	}
	if r := pickText(bySpan[spans.root], inputKeys); r != nil {
		return value(r)
	}
	own := map[string]bool{}
	for _, id := range spans.own {
		own[id] = true
	}
	for _, r := range rows {
		if own[r.SpanID] && r.Key != ingest.OmittedTextKey {
			return value(pickText(bySpan[r.SpanID], inputKeys))
		}
	}
	return ""
}

// shortQuestion is text on one line, at most maxQuestionRunes long, with an ellipsis when it was cut.
func shortQuestion(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= maxQuestionRunes {
		return string(runes)
	}
	return string(runes[:maxQuestionRunes-1]) + "…"
}
