package analytics

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The text of a turn: which stored text is the prompt, the answer, the input, result and error of each tool call and the
// text of each retrieved item, each with a state. A text is live when it holds a value received inside the text
// retention of the project.

const (
	// maxTextCalls is the tool calls a response covers; later ones are left out.
	maxTextCalls = 100
	// maxItemRows is the item text rows read for each turn of a read; items past them are not shown.
	maxItemRows = maxTextCalls * maxItemsPerCall
	// fallbackRows is the rows read to find the first input and the last output of the turn's own spans.
	fallbackRows = 50
	// maxResponseTextBytes is the text a response holds; values past it are not shown.
	maxResponseTextBytes = 2 * 1024 * 1024
	// maxValueBytes is the largest value one row holds (the per-attribute cap of ingestion).
	maxValueBytes = 64 * 1024
	// reasoningKey is the attribute that holds the reasoning alone, as plain text.
	reasoningKey = "ai.response.reasoning"
)

var (
	inputKeys  = []string{"input.value", "gen_ai.input.messages", "gen_ai.tool.call.arguments", "traceloop.entity.input", "gen_ai.prompt"}
	outputKeys = []string{"output.value", "gen_ai.output.messages", "gen_ai.tool.call.result", "traceloop.entity.output", "gen_ai.completion"}
)

// itemContentKeys are the keys that hold the text of the item of rank rank, first match wins.
func itemContentKeys(rank int) []string {
	return []string{
		fmt.Sprintf("retrieval.documents.%d.document.content", rank),
		fmt.Sprintf("reranker.output_documents.%d.document.content", rank),
	}
}

// TextValue is one text of a turn with its state.
type TextValue struct {
	State      string  `json:"state" enum:"stored,truncated,expired,over_cap,not_received,not_shown,no_text"`
	Text       *string `json:"text" nullable:"true"`
	Key        *string `json:"key" nullable:"true"`
	Bytes      *int32  `json:"bytes" nullable:"true"`
	ReceivedAt *string `json:"receivedAt" nullable:"true" format:"date-time"`
	// KeptBytes is the size of the stored value of a truncated text that Text was taken out of.
	KeptBytes *int32 `json:"keptBytes,omitempty"`
	// cleaned is true when Text was taken out of a longer stored value.
	cleaned bool
}

// ItemText is the text of a retrieved item, by rank.
type ItemText struct {
	Rank    int       `json:"rank"`
	Content TextValue `json:"content"`
}

// ToolCallText is the text of a tool call.
type ToolCallText struct {
	ToolCallID string     `json:"toolCallId"`
	Input      TextValue  `json:"input"`
	Output     TextValue  `json:"output"`
	Error      TextValue  `json:"error"`
	Items      []ItemText `json:"items"`
}

// TurnText is the text of one turn.
type TurnText struct {
	StoreText          bool           `json:"storeText"`
	RetentionDays      int            `json:"retentionDays"`
	Prompt             TextValue      `json:"prompt"`
	Answer             TextValue      `json:"answer"`
	Thinking           TextValue      `json:"thinking"`
	ToolCalls          []ToolCallText `json:"toolCalls"`
	ToolCallsTruncated bool           `json:"toolCallsTruncated"`
}

// textRow is a text row without its value.
type textRow struct {
	ID          int64
	Seq         int64
	TraceID     string
	SpanID      string
	Key         string
	Bytes       int32
	Truncated   bool
	ReceivedAt  time.Time
	OmittedKeys []string
	Live        bool
	Expired     bool
}

// found is a text to show: a row, nothing (nil row), or a row a bound left unread.
type found struct {
	row    *textRow
	unread bool
}

type keyedRows map[string]*textRow

// bySpanKey is the rows by span, then key; a span sent twice is stored twice and its latest copy wins.
func bySpanKey(rows []textRow) map[string]keyedRows {
	sorted := append([]textRow(nil), rows...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Seq < sorted[j].Seq })
	out := map[string]keyedRows{}
	for i := range sorted {
		r := &sorted[i]
		if out[r.SpanID] == nil {
			out[r.SpanID] = keyedRows{}
		}
		out[r.SpanID][r.Key] = r
	}
	return out
}

// bySeqKey is the rows by ledger seq, then key.
func bySeqKey(rows []textRow) map[int64]keyedRows {
	out := map[int64]keyedRows{}
	for i := range rows {
		r := &rows[i]
		if out[r.Seq] == nil {
			out[r.Seq] = keyedRows{}
		}
		out[r.Seq][r.Key] = r
	}
	return out
}

// pickText is the first of keys the texts have; else the omitted marker of the span when one of keys is among the texts
// it stands for; else nil.
func pickText(texts keyedRows, keys []string) *textRow {
	for _, k := range keys {
		if r, ok := texts[k]; ok {
			return r
		}
	}
	marker := texts[ingest.OmittedTextKey]
	if marker == nil {
		return nil
	}
	for _, mk := range marker.OmittedKeys {
		if slices.Contains(keys, mk) {
			return marker
		}
	}
	return nil
}

// ownLlmSpans is the LLM calls of the turn: descendants of root (not itself) that are LLM spans, outside every tool call.
func ownLlmSpans(t *DetailTrace, root string, calls map[string]bool) []string {
	children := map[string][]string{}
	for _, s := range t.Spans {
		if s.ParentSpanID != nil {
			children[*s.ParentSpanID] = append(children[*s.ParentSpanID], s.SpanID)
		}
	}
	var out []string
	seen := map[string]bool{root: true}
	queue := append([]string(nil), children[root]...)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if calls[id] || seen[id] {
			continue
		}
		seen[id] = true
		if s := t.ByID[id]; s != nil && s.LlmOperation != nil {
			out = append(out, id)
		}
		queue = append(queue, children[id]...)
	}
	return out
}

// withinBudget is the ids of the rows whose values fit in the response, in order (each value counted once).
func withinBudget(rows []*textRow) map[int64]bool {
	ids := map[int64]bool{}
	budget := int64(maxResponseTextBytes)
	for _, r := range rows {
		if ids[r.ID] {
			continue
		}
		size := int64(min(r.Bytes, maxValueBytes))
		if size > budget {
			continue
		}
		budget -= size
		ids[r.ID] = true
	}
	return ids
}

// itemPair is an item shown: the call that returned it, its rank and the seq of that call's span version.
type itemPair struct {
	callID string
	rank   int
	seq    int64
}

// itemKeyPairs is exactly the (span seq, key) pairs of the items shown.
func itemKeyPairs(items []itemPair) (seqs []int64, pairs []string) {
	seen := map[string]bool{}
	for _, it := range items {
		for _, k := range itemContentKeys(it.rank) {
			p := fmt.Sprintf("%d|%s", it.seq, k)
			if !seen[p] {
				seen[p] = true
				seqs = append(seqs, it.seq)
				pairs = append(pairs, p)
			}
		}
	}
	return seqs, pairs
}

// textView is one text as the response shows it. values holds the fetched values by row id.
func textView(f found, values map[int64]string, fetched map[int64]bool) TextValue {
	if f.row == nil && !f.unread {
		return TextValue{State: stateNotReceived}
	}
	if f.unread {
		return TextValue{State: "not_shown"}
	}
	r := f.row
	at := wire.ISO(r.ReceivedAt)
	base := TextValue{Key: &r.Key, Bytes: &r.Bytes, ReceivedAt: &at}
	if text, ok := values[r.ID]; ok {
		base.Text = &text
		base.State = "stored"
		if r.Truncated {
			base.State = stateTruncated
		}
		return base
	}
	switch {
	case r.Live && !fetched[r.ID]:
		base.State = "not_shown"
	case r.Expired || r.Live:
		base.State = "expired"
	default:
		base.State = "over_cap"
	}
	return base
}

// shownTexts is the values read for a response, by row id, and the rows they were asked for.
type shownTexts struct {
	values  map[int64]string
	fetched map[int64]bool
	// original keeps the texts of a turn as they are stored.
	original bool
}

func (s shownTexts) text(f found) TextValue { return textView(f, s.values, s.fetched) }

// question is the text of a question, read out of the messages that hold it.
func (s shownTexts) question(f found) TextValue { return s.plain(f, messageValue.question) }

// answer is the text of an answer, read out of the messages that hold it.
func (s shownTexts) answer(f found) TextValue { return s.plain(f, messageValue.answer) }

func (s shownTexts) plain(f found, role func(messageValue) (string, bool)) TextValue {
	if s.original {
		return s.text(f)
	}
	return plainText(s.text(f), role)
}

// plainText is the text of a role. Messages with no text for it are an empty one that says so.
func plainText(v TextValue, role func(messageValue) (string, bool)) TextValue {
	if v.Text == nil {
		return v
	}
	text := readRole(*v.Key, *v.Text, v.State == stateTruncated, role)
	if text == "" && v.State == "stored" {
		v.State = stateNoText
	}
	v.cleaned = text != *v.Text
	if v.cleaned && v.State == stateTruncated {
		kept := wire.Int32(len(*v.Text))
		v.KeptBytes = &kept
	}
	v.Text = &text
	return v
}

// thinking is the reasoning the messages of these rows hold, each part once: not_received when they hold none, and
// not_shown when a row that can hold some was left unread.
func (s shownTexts) thinking(rows []*textRow) TextValue {
	out := reasoning{value: TextValue{State: stateNotReceived}, seen: map[string]bool{}}
	for _, r := range rows {
		out.addFrom(s.text(found{row: r}))
	}
	if len(out.parts) == 0 {
		return out.value
	}
	text := strings.Join(out.parts, "\n\n")
	if s.original {
		text = joinStored(out.sources)
	}
	out.value.cleaned = !s.original && out.extracted
	out.value.Text = &text
	// A truncated thinking keeps the size that was sent, and says how much of its value was kept.
	if out.value.State != stateTruncated {
		size := wire.Int32(len(text))
		out.value.Bytes = &size
	}
	return out.value
}

// reasoning gathers the thinking of a turn from the texts that can hold it; value is that of the first that does.
type reasoning struct {
	value TextValue
	parts []string
	seen  map[string]bool
	// sources is the stored values the parts come from, and extracted is true when one of them holds more than reasoning.
	sources   []string
	extracted bool
}

// addFrom is add, keeping the value of a text that held reasoning not met before.
func (r *reasoning) addFrom(v TextValue) {
	held := len(r.parts)
	r.add(v)
	if len(r.parts) > held {
		r.sources = append(r.sources, *v.Text)
		r.extracted = r.extracted || *v.Key != reasoningKey
	}
}

func (r *reasoning) add(v TextValue) {
	if v.Text == nil {
		if v.State == "not_shown" && len(r.parts) == 0 {
			r.value.State = v.State
		}
		return
	}
	var parts []string
	if *v.Key == reasoningKey {
		add(&parts, *v.Text)
	} else if messages, ok := readMessageValue(*v.Key, *v.Text, v.State == stateTruncated); ok {
		parts = messages.thinking()
	}
	for _, part := range parts {
		if r.seen[part] {
			continue
		}
		r.seen[part] = true
		if len(r.parts) == 0 {
			r.value = v
		}
		if v.State == stateTruncated {
			kept := wire.Int32(len(*v.Text))
			r.value.State, r.value.Bytes, r.value.KeptBytes = v.State, v.Bytes, &kept
		}
		r.parts = append(r.parts, part)
	}
}

// joinStored is several stored values as one: a JSON list when each of them is JSON, else one after the other.
func joinStored(values []string) string {
	if len(values) == 1 {
		return values[0]
	}
	if list := "[" + strings.Join(values, ",") + "]"; json.Valid([]byte(list)) {
		return list
	}
	return strings.Join(values, "\n\n")
}
