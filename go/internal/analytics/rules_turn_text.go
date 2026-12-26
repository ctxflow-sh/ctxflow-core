package analytics

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The text of a turn: which stored text is the prompt, the answer, the input, result and error of each tool call and the
// text of each retrieved item, each with a state. A text is live when it holds a value received inside the text
// retention of the project.

const (
	// maxTextCalls is the tool calls a response covers; later ones are left out.
	maxTextCalls = 100
	// maxItemRows is the item text rows read for each turn of a read; items past them are not shown.
	maxItemRows = maxTextCalls * maxItemsPerCall
	// fallbackRows is the values read to find the first input and the last output of the turn's own spans: the values of
	// one copy of a span, which holds at most 256 of them.
	fallbackRows = 257
	// thinkingRowLimit is the values read to find the reasoning of a turn.
	thinkingRowLimit = 50
	// maxResponseTextBytes is the text a response holds; values past it are not shown.
	maxResponseTextBytes = 2 * 1024 * 1024
	// reasoningKey is the attribute that holds the reasoning alone, as plain text.
	reasoningKey = "ai.response.reasoning"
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
	State      string  `json:"state" enum:"stored,truncated,expired,over_cap,not_received,not_shown,no_text,not_found"`
	Text       *string `json:"text" nullable:"true"`
	Key        *string `json:"key" nullable:"true"`
	Bytes      *int32  `json:"bytes" nullable:"true"`
	ReceivedAt *string `json:"receivedAt" nullable:"true" format:"date-time"`
	// KeptBytes is the size of the stored value of a cut text that Text was taken out of; for a text of many parts it is
	// the sum of their stored values.
	KeptBytes *int32 `json:"keptBytes,omitempty"`
	// cleaned is true when Text was taken out of a longer stored value.
	cleaned bool
	// cut is true when Text ends before its stored value does.
	cut bool
	// Reason is why a question or an answer is not found; present only with state not_found.
	Reason string `json:"reason,omitempty" enum:"answered,no_person,no_role,cut_after,cut_before,tool_calls_only" doc:"Why a question or an answer is not found; only with state not_found."`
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
	ID int64
	// Contents is the contents of a split value, 0 for an inline one; Object is whether the first one starts as a JSON
	// object, and Last, above 0, the messages of a list read from its end.
	Contents, Last int
	Object         bool
	// Stored is the bytes of the value as stored, which can be less than Bytes, its size as received.
	Stored      int32
	Seq         int64
	TraceID     string
	SpanID      string
	Location    string
	Position    int32
	Key         string
	Bytes       int32
	Truncated   bool
	ReceivedAt  time.Time
	OmittedKeys []string
	Live        bool
	Expired     bool
	// Structured is true for a value that is a JSON object or list.
	Structured bool
	// More is true for a read that left out earlier messages of the span.
	More bool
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

// roleKeys is what a read of the texts of roles asks for: the whole-text keys, the key patterns of indexed messages and
// of their tool calls, and the keys of event texts.
func roleKeys(roles ...semconv.TextRole) (keys, patterns, eventKeys []string) {
	for _, r := range roles {
		keys = append(keys, semconv.TextKeys(r)...)
		patterns = append(patterns, semconv.IndexedMessageKeyPattern(r), semconv.IndexedCallKeyPattern(r))
		eventKeys = append(append(eventKeys, semconv.EventTextKeys(r)...), semconv.CallEventKeys(r)...)
	}
	return keys, patterns, eventKeys
}

// keyOfRole is whether a key holds a text of a role: a whole text, an indexed message or an event text.
func keyOfRole(key string, role semconv.TextRole) bool {
	k, indexed := semconv.ParseIndexedMessageKey(key)
	return slices.Contains(semconv.TextKeys(role), semconv.NormalizeKey(key)) || semconv.IsEventTextKey(role, key) || (indexed && k.Role == role)
}

// isMarker is whether a row is the omitted marker of its span.
func isMarker(r *textRow) bool { return semconv.NormalizeKey(r.Key) == ingest.OmittedTextKey }

// fallbackKeys is the whole-text keys of a role, and for an output the reasoning, which stands for a reply with no text.
func fallbackKeys(role semconv.TextRole) []string {
	keys := slices.Clone(semconv.TextKeys(role))
	if role == semconv.TextOutput {
		keys = append(keys, reasoningKey)
	}
	return keys
}

// withinBudget is the ids of the rows whose values fit in the text of one response, in order (each value counted once).
func withinBudget(rows []*textRow, budget int64) map[int64]bool {
	ids := map[int64]bool{}
	for _, r := range rows {
		if ids[r.ID] {
			continue
		}
		size := int64(r.Stored)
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

// itemKeyPairs is exactly the (span seq, key) pairs of the items shown, and the span seqs they come from, each once.
func itemKeyPairs(items []itemPair) (seqs []int64, pairs []string) {
	seenPair, seenSeq := map[string]bool{}, map[int64]bool{}
	for _, it := range items {
		if !seenSeq[it.seq] {
			seenSeq[it.seq] = true
			seqs = append(seqs, it.seq)
		}
		for _, k := range itemContentKeys(it.rank) {
			p := fmt.Sprintf("%d|%s", it.seq, k)
			if !seenPair[p] {
				seenPair[p] = true
				pairs = append(pairs, p)
			}
		}
	}
	return seqs, pairs
}

// textView is one text as the response shows it. values holds the fetched values by row id.
func textView(f found, values map[int64]string, fetched map[int64]bool) TextValue {
	if len(f.parts) > 0 {
		return assembledView(f, values, fetched)
	}
	if f.row == nil && !f.unread {
		return TextValue{State: stateNotReceived}
	}
	if f.unread {
		return TextValue{State: "not_shown"}
	}
	r := f.row
	if f.silent && !r.Expired {
		key, empty, at := r.Key, "", wire.ISO(r.ReceivedAt)
		return TextValue{State: stateNoText, Text: &empty, Key: &key, ReceivedAt: &at}
	}
	at := wire.ISO(r.ReceivedAt)
	base := TextValue{Key: &r.Key, Bytes: &r.Bytes, ReceivedAt: &at}
	if text, ok := values[r.ID]; ok {
		base.Text = &text
		base.State = stateStored
		if r.Truncated {
			kept := wire.Int32(int(r.Stored))
			base.State, base.KeptBytes = stateTruncated, &kept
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

// assembledView is a text of many parts: one block per part (`speaker: content`), blocks separated by a blank line. It is
// shown only when every content is there; else it has the state of the first part that is not.
func assembledView(f found, values map[int64]string, fetched map[int64]bool) TextValue {
	texts := contentParts(f.parts)
	truncated := slices.ContainsFunc(texts, func(p textPart) bool { return p.row.Truncated })
	base := assembledBase(f.label, f.parts, texts)
	// Messages with no content still expire, as their role rows do.
	if len(texts) == 0 && f.parts[0].row.Expired {
		base.State = "expired"
		return base
	}
	blocks, missing := assembledBlocks(f.parts, values)
	if missing != nil {
		base.State = textView(found{row: missing}, values, fetched).State
		return base
	}
	text := strings.Join(blocks, "\n\n")
	base.Text, base.State = &text, stateStored
	if truncated || f.incomplete {
		base.State, base.KeptBytes = stateTruncated, storedBytes(texts, values)
	}
	return base
}

// contentParts is the parts whose value is shown.
func contentParts(parts []textPart) []textPart {
	return slices.DeleteFunc(slices.Clone(parts), func(p textPart) bool { return !p.content() })
}

// assembledBlocks is one block per message with content, its parts a line each; missing is the first content row with
// no value.
func assembledBlocks(parts []textPart, values map[int64]string) (blocks []string, missing *textRow) {
	for _, group := range byMessage(parts) {
		said := false
		for _, p := range group {
			if !p.content() {
				continue
			}
			content, ok := values[p.row.ID]
			if !ok {
				return nil, p.row
			}
			if said {
				blocks[len(blocks)-1] += "\n" + content
				continue
			}
			if speaker := p.speakerName(values); speaker != "" {
				content = speaker + ": " + content
			}
			blocks, said = append(blocks, content), true
		}
	}
	return blocks, nil
}

// storedBytes is the size of the stored values of these texts: without the speakers and blank lines they are joined
// with, so that it compares with the size received.
func storedBytes(texts []textPart, values map[int64]string) *int32 {
	var size int
	for _, p := range texts {
		size += len(values[p.row.ID])
	}
	kept := wire.Int32(size)
	return &kept
}

// assembledBase is what a text of many parts is before its values: its size is that of its texts, and it arrived with
// the last of its parts.
func assembledBase(label string, parts, texts []textPart) TextValue {
	var size int64
	for _, p := range texts {
		size += int64(p.row.Bytes)
	}
	var at time.Time
	for _, p := range parts {
		if p.row.ReceivedAt.After(at) {
			at = p.row.ReceivedAt
		}
	}
	bytes, received := int32(min(size, math.MaxInt32)), wire.ISO(at)
	return TextValue{Key: &label, Bytes: &bytes, ReceivedAt: &received}
}

// shownTexts is the values read for a response, by row id, and the rows they were asked for.
type shownTexts struct {
	values  map[int64]string
	fetched map[int64]bool
	// limits is how far the value of each row was read (see TextValues).
	limits map[int64]int
	// original keeps the texts of a turn as they are stored.
	original bool
}

func (s shownTexts) text(f found) TextValue {
	v := textView(f, s.values, s.fetched)
	if f.row != nil && len(f.parts) == 0 && v.Text != nil {
		v.cut = s.cutRow(f.row, *v.Text)
	}
	return v
}

// cutRow is whether the value of a row ends before its stored one does: it was cut when stored, or it was read up to its limit.
func (s shownTexts) cutRow(r *textRow, value string) bool {
	limit := s.limits[r.ID]
	return r.Truncated || (limit > 0 && utf8.RuneCountInString(value) >= limit)
}

// tool is the input or the result of a tool call as plain text (see toolText).
func (s shownTexts) tool(f found) TextValue {
	v := s.text(f)
	if s.original || v.Text == nil {
		return v
	}
	text := toolText(*v.Text, v.cut)
	if len(f.parts) > 0 {
		var texts []string
		for _, p := range f.parts {
			if p.content() {
				texts = append(texts, toolText(s.values[p.row.ID], s.cutRow(p.row, s.values[p.row.ID])))
			}
		}
		text = strings.Join(texts, "\n\n")
	}
	v.cleaned = text != *v.Text
	v.Text = &text
	return v
}

// thinking is the reasoning of the output of the turn span and of each of the turn's own spans, in the order of their
// starts, each part once: not_received when they hold none, and not_shown when a row that can hold some was left unread.
func (s shownTexts) thinking(rows []*textRow) TextValue {
	out := reasoning{value: TextValue{State: stateNotReceived}, seen: map[string]bool{}}
	for _, span := range bySpanInOrder(rows) {
		s.spanReasoning(span, &out)
	}
	if len(out.parts) == 0 {
		return out.value
	}
	text := strings.Join(out.parts, "\n\n")
	// Both views say the size of the reasoning itself.
	size := wire.Int32(len(text))
	if s.original {
		text = joinStored(out.sources)
	}
	out.value.cleaned = !s.original && out.extracted
	out.value.Text = &text
	// A truncated thinking keeps the size that was sent, and says how much of its value was kept.
	if out.value.State != stateTruncated {
		out.value.Bytes = &size
	}
	return out.value
}

// bySpanInOrder is the rows of each span, the spans in the order their first row comes.
func bySpanInOrder(rows []*textRow) []*spanRows {
	var order []string
	perSpan := map[string][]textRow{}
	for _, r := range rows {
		span := r.TraceID + "-" + r.SpanID
		if perSpan[span] == nil {
			order = append(order, span)
		}
		perSpan[span] = append(perSpan[span], *r)
	}
	out := make([]*spanRows, len(order))
	for i, span := range order {
		out[i] = bySpan(perSpan[span])[perSpan[span][0].SpanID]
	}
	return out
}

// spanReasoning adds the reasoning of a span: the attribute that holds it alone, and what the messages of its outputs
// hold.
func (s shownTexts) spanReasoning(sr *spanRows, out *reasoning) {
	if r, ok := sr.keyed[reasoningKey]; ok {
		out.addAttribute(s, r)
	}
	for _, f := range sr.textsOf(semconv.TextOutput) {
		for _, r := range f.rows() {
			if r != nil {
				out.unread(s, r)
			}
		}
		for _, m := range s.side(f, semconv.TextOutput).replies() {
			for _, t := range m.thinking {
				out.add(s, t)
			}
		}
	}
}

// reasoning gathers the thinking of a turn from the texts that hold it; value is that of the first that does.
type reasoning struct {
	value TextValue
	parts []string
	seen  map[string]bool
	// sources is the stored values the parts come from, and extracted is true when one of them holds more than reasoning.
	sources   []string
	read      map[int64]bool
	extracted bool
}

// addAttribute adds the value of the attribute that holds the reasoning alone.
func (r *reasoning) addAttribute(s shownTexts, row *textRow) {
	value, read := s.values[row.ID]
	switch {
	case !read:
		r.unread(s, row)
	case strings.TrimSpace(value) != "":
		r.add(s, thought{text: value, row: row})
	}
}

// unread notes a row that can hold reasoning and was left unread.
func (r *reasoning) unread(s shownTexts, row *textRow) {
	if len(r.parts) == 0 && row.Live && !s.fetched[row.ID] {
		r.value.State = "not_shown"
	}
}

// add adds one part of reasoning, keeping the value of one that held some not met before.
func (r *reasoning) add(s shownTexts, t thought) {
	if r.seen[t.text] {
		return
	}
	r.seen[t.text] = true
	v := s.text(found{row: t.row})
	if len(r.parts) == 0 {
		r.value = v
	}
	if v.State == stateTruncated {
		kept := wire.Int32(int(t.row.Stored))
		r.value.State, r.value.Bytes, r.value.KeptBytes = v.State, v.Bytes, &kept
	}
	r.parts = append(r.parts, t.text)
	if r.read == nil {
		r.read = map[int64]bool{}
	}
	if !r.read[t.row.ID] {
		r.read[t.row.ID] = true
		r.sources = append(r.sources, s.values[t.row.ID])
		r.extracted = r.extracted || semconv.NormalizeKey(t.row.Key) != reasoningKey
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
