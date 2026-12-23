package analytics

import (
	"slices"
	"strings"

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

// questionRow is the input row a question comes from, with the start of its value: empty when the value is not live (past the text
// retention, or never stored).
type questionRow struct {
	TraceID     string
	SpanID      string
	Key         string
	Seq         int64
	Truncated   bool
	OmittedKeys []string
	Value       string
}

// rowsOfSpans is the rows of these spans among the rows of a trace.
func rowsOfSpans(rows []questionRow, spanIDs []string) []questionRow {
	return slices.DeleteFunc(slices.Clone(rows), func(r questionRow) bool { return !slices.Contains(spanIDs, r.SpanID) })
}

// pickQuestion is the question of the input row read for a turn. found is false when it has none; the question is empty
// when its value is not to show.
func pickQuestion(rows []questionRow) (question string, found bool) {
	if len(rows) == 0 {
		return "", false
	}
	r := rows[0]
	text := textRow{Seq: r.Seq, SpanID: r.SpanID, Key: r.Key, OmittedKeys: r.OmittedKeys}
	switch picked := pickText(keyedRows{semconv.NormalizeKey(r.Key): &text}, semconv.TextKeys(semconv.TextInput)); {
	case picked == nil:
		return "", false
	case picked.Key == ingest.OmittedTextKey:
		return "", true
	}
	return readRole(r.Key, r.Value, r.Truncated, messageValue.question), true
}

// shortQuestion is text on one line, at most maxQuestionRunes long, with an ellipsis when it was cut.
func shortQuestion(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= maxQuestionRunes {
		return string(runes)
	}
	return string(runes[:maxQuestionRunes-1]) + "…"
}
