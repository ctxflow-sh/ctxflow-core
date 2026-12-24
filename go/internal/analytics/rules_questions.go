package analytics

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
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

// questionRow is an input row a question comes from, with the start of its value: empty when the value is not live (past
// the text retention, or never stored).
type questionRow struct {
	textRow
	Value string
}

// rowsOfSpans is the rows of these spans among the rows of a trace.
func rowsOfSpans(rows []questionRow, spanIDs []string) []questionRow {
	return slices.DeleteFunc(slices.Clone(rows), func(r questionRow) bool { return !slices.Contains(spanIDs, r.SpanID) })
}

// pickQuestion is the question of the input rows read for a turn: the first span's, read as the question of the turn
// text is. found is false when they hold none; the question is empty when its value is not to show.
func pickQuestion(rows []questionRow) (question string, found bool) {
	if len(rows) == 0 {
		return "", false
	}
	texts := make([]textRow, len(rows))
	shown := shownTexts{values: map[int64]string{}, fetched: map[int64]bool{}}
	for i, r := range rows {
		texts[i] = r.textRow
		// A value that is not JSON and reaches the limit read for it was cut by it (JSON comes whole).
		texts[i].Truncated = r.Truncated || (!looksJSON(r.Value) && utf8.RuneCountInString(r.Value) >= questionReadChars)
		if r.Live {
			shown.values[r.ID], shown.fetched[r.ID] = r.Value, true
		}
	}
	picked := pickRole(bySpan(texts)[rows[0].SpanID], semconv.TextInput)
	switch {
	case picked.empty():
		return "", false
	case picked.row != nil && semconv.NormalizeKey(picked.row.Key) == ingest.OmittedTextKey:
		return "", true
	}
	if text := shown.question(picked).Text; text != nil {
		return *text, true
	}
	return "", true
}

// shortQuestion is text on one line, at most maxQuestionRunes long, with an ellipsis when it was cut.
func shortQuestion(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= maxQuestionRunes {
		return string(runes)
	}
	return string(runes[:maxQuestionRunes-1]) + "…"
}
