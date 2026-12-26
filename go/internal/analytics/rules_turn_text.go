package analytics

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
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
	// openInferencePrefix starts the keys of the OpenInference indexed messages (see rawKey).
	openInferencePrefix = "llm."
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
	// KeptBytes is the size of the stored value of a truncated text that Text was taken out of; for a text of many parts
	// it is the sum of their stored values. In the original view of a question that is not known, with nothing cut, it
	// equals Bytes.
	KeptBytes *int32 `json:"keptBytes,omitempty"`
	// cleaned is true when Text was taken out of a longer stored value.
	cleaned bool
	// event is true when Text is the text of an event, and cut when it ends before its stored value does.
	event, cut bool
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
	// PartIDs are the rows that hold the value: its own, or those of its parts.
	PartIDs []int64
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
}

// textPart is one block of an assembled text: a message or an event. The speaker comes from a row (the role of an
// indexed message) or is fixed (an event).
type textPart struct {
	speaker    string
	speakerRow *textRow
	row        *textRow
	// replies is true for the text of an output event that names no speaker: the model wrote it.
	replies bool
	// continues is true for a further content part of the indexed message of the part before it.
	continues bool
	// reasoning is true for a content part that holds reasoning, not a text of its message.
	reasoning bool
	// bare is true for an indexed message with no text (an image or a file alone): row is its role row.
	bare bool
}

// speakerName is the speaker of a part: the value of its role row when it has one, else its fixed speaker. A role sent
// with no value is stored as "null", and names nobody.
func (p textPart) speakerName(values map[int64]string) string {
	if p.speakerRow != nil {
		if v, ok := values[p.speakerRow.ID]; ok {
			if v == "null" {
				return ""
			}
			return v
		}
	}
	return p.speaker
}

// found is a text to show: a row, the parts of an assembled text (label is its key), nothing (nil row), or a row a bound
// left unread.
type found struct {
	row    *textRow
	parts  []textPart
	label  string
	unread bool
	// incomplete is an assembled text that lacks parts the row caps left out.
	incomplete bool
	// silent is a row that shows there was an output with no text: the text is empty.
	silent bool
}

// empty is a text with nothing to show: no row, no part, and nothing left unread.
func (f found) empty() bool { return f.row == nil && len(f.parts) == 0 }

// rows is every row the text needs a value of.
func (f found) rows() []*textRow {
	if len(f.parts) == 0 {
		return []*textRow{f.row}
	}
	var out []*textRow
	for _, p := range f.parts {
		out = append(out, p.speakerRow, p.row)
	}
	return out
}

type keyedRows map[string]*textRow

// spanRows is the text rows of one span: its span and status texts by key (the latest copy of a span sent twice wins) and
// the rows of indexed messages and events, which come in many per key, in order received.
type spanRows struct {
	keyed keyedRows
	multi []*textRow
}

// bySpan is the rows by span.
func bySpan(rows []textRow) map[string]*spanRows {
	sorted := append([]textRow(nil), rows...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Seq < sorted[j].Seq })
	out := map[string]*spanRows{}
	for i := range sorted {
		r := &sorted[i]
		sr := out[r.SpanID]
		if sr == nil {
			sr = &spanRows{keyed: keyedRows{}}
			out[r.SpanID] = sr
		}
		if _, indexed := semconv.ParseIndexedMessageKey(r.Key); indexed || r.Location == ingest.LocationEvent {
			sr.multi = append(sr.multi, r)
		} else {
			sr.keyed[semconv.NormalizeKey(r.Key)] = r
		}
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

// roleKeys is what a read of the texts of roles asks for: the whole-text keys, the key patterns of indexed messages and
// the keys of event texts.
func roleKeys(roles ...semconv.TextRole) (keys, patterns, eventKeys []string) {
	for _, r := range roles {
		keys = append(keys, semconv.TextKeys(r)...)
		patterns = append(patterns, semconv.IndexedMessageKeyPattern(r))
		eventKeys = append(eventKeys, semconv.EventTextKeys(r)...)
	}
	return keys, patterns, eventKeys
}

// fallbackKeys is the whole-text keys of a role, and for an output the reasoning, which stands for a reply with no text.
func fallbackKeys(role semconv.TextRole) []string {
	keys := slices.Clone(semconv.TextKeys(role))
	if role == semconv.TextOutput {
		keys = append(keys, reasoningKey)
	}
	return keys
}

// pickRole is the input or the output of a span, first of: a whole-text key (the first of the list that is there); the
// indexed messages; the event texts; the omitted marker when it stands for one of these. The OpenInference messages come
// before the raw request or response they were read from. The assembled texts come from the latest copy of the span that
// has them.
func pickRole(sr *spanRows, role semconv.TextRole) found {
	if sr == nil {
		return found{}
	}
	marker := sr.keyed[ingest.OmittedTextKey]
	omitted := func(match func(key string) bool) bool {
		return marker != nil && slices.ContainsFunc(marker.OmittedKeys, match)
	}
	indexedOmitted := omitted(func(k string) bool { return indexedOf(k) == role })
	eventOmitted := omitted(func(k string) bool { return semconv.IsEventTextKey(role, k) })
	if _, raw := sr.keyed[rawKey(role)]; raw {
		documented := slices.DeleteFunc(slices.Clone(sr.multi), func(r *textRow) bool {
			return !strings.HasPrefix(semconv.NormalizeKey(r.Key), openInferencePrefix)
		})
		// A request is left for its messages only when one of them has a content row, a response only when one has a content.
		if f := indexedMessages(documented, role); (role == semconv.TextInput && hasContentRow(f.parts)) || hasContent(f.parts) {
			f.incomplete = indexedOmitted
			return f
		}
	}
	for _, k := range semconv.TextKeys(role) {
		if r, ok := sr.keyed[k]; ok {
			return found{row: r}
		}
	}
	// Texts the caps left out may be some of the messages of an assembled text: it is not shown as complete.
	if f := indexedMessages(sr.multi, role); len(f.parts) > 0 {
		f.incomplete = indexedOmitted
		return f
	}
	if f := eventTexts(sr.multi, role); len(f.parts) > 0 {
		f.incomplete = eventOmitted
		return f
	}
	wholeOmitted := omitted(func(k string) bool { return slices.Contains(semconv.TextKeys(role), semconv.NormalizeKey(k)) })
	if wholeOmitted || indexedOmitted || eventOmitted {
		return found{row: marker}
	}
	return silentReply(sr, role)
}

// silentReply is what a span with no text for the role has. An output that only reasons has an empty text, which is not
// the same as a text that was never received.
func silentReply(sr *spanRows, role semconv.TextRole) found {
	if r, ok := sr.keyed[reasoningKey]; ok && role == semconv.TextOutput {
		return found{row: r, silent: true}
	}
	return found{}
}

// rawKey is the attribute OpenInference writes the raw request or response to, beside its indexed messages.
func rawKey(role semconv.TextRole) string {
	if role == semconv.TextInput {
		return "input.value"
	}
	return "output.value"
}

// hasContentRow is whether one of the parts is a content of its message, also an empty one: roles alone say less than
// the raw request.
func hasContentRow(parts []textPart) bool {
	return slices.ContainsFunc(parts, func(p textPart) bool { return !p.bare })
}

// hasContent is whether one of the parts holds something.
func hasContent(parts []textPart) bool {
	return slices.ContainsFunc(parts, func(p textPart) bool { return !p.bare && p.row.Bytes > 0 })
}

// indexedOf is the role of an indexed message key, or "".
func indexedOf(key string) semconv.TextRole {
	k, _ := semconv.ParseIndexedMessageKey(key)
	return k.Role
}

// latestCopy is the rows of the newest copy (seq) of the span among rows.
func latestCopy(rows []*textRow) []*textRow {
	if len(rows) == 0 {
		return nil
	}
	newest := slices.MaxFunc(rows, func(a, b *textRow) int { return int(a.Seq - b.Seq) }).Seq
	return slices.DeleteFunc(slices.Clone(rows), func(r *textRow) bool { return r.Seq != newest })
}

// indexedRows is the rows of one indexed message: its role, its contents by their place (-1 for the content of the
// message itself) and the places that hold reasoning.
type indexedRows struct {
	role      *textRow
	contents  map[int]*textRow
	reasoning map[int]bool
}

// indexedMessages is the messages of a role in index order, each as its contents with its role. An input message with no
// content row is bare; an output one is left out.
func indexedMessages(rows []*textRow, role semconv.TextRole) found {
	var mine []*textRow
	for _, r := range rows {
		if k, ok := semconv.ParseIndexedMessageKey(r.Key); ok && k.Role == role && r.Location == ingest.LocationSpan {
			mine = append(mine, r)
		}
	}
	messages := byIndex(latestCopy(mine))
	f := found{}
	for _, i := range slices.Sorted(maps.Keys(messages)) {
		m := messages[i]
		parts := m.parts(role)
		if f.label == "" && len(parts) > 0 {
			f.label = indexedPrefix(parts[0].row.Key)
		}
		f.parts = append(f.parts, parts...)
	}
	return f
}

// byIndex is the rows of indexed messages by message index.
func byIndex(rows []*textRow) map[int]*indexedRows {
	messages := map[int]*indexedRows{}
	for _, r := range rows {
		k, _ := semconv.ParseIndexedMessageKey(r.Key)
		m := messages[k.Index]
		if m == nil {
			m = &indexedRows{contents: map[int]*textRow{}, reasoning: map[int]bool{}}
			messages[k.Index] = m
		}
		switch k.Field {
		case semconv.MessageContent:
			m.contents[k.Part] = r
		case semconv.MessageRole:
			m.role = r
		default:
			m.reasoning[k.Part] = true
		}
	}
	return messages
}

// parts is the parts of one indexed message: its contents by their place, or the bare part of an input one with none.
func (m *indexedRows) parts(role semconv.TextRole) []textPart {
	if len(m.contents) == 0 && m.role != nil && role == semconv.TextInput {
		return []textPart{{speakerRow: m.role, row: m.role, bare: true}}
	}
	var parts []textPart
	for n, place := range slices.Sorted(maps.Keys(m.contents)) {
		parts = append(parts, textPart{speakerRow: m.role, row: m.contents[place], continues: n > 0, reasoning: m.reasoning[place]})
	}
	return parts
}

// indexedPrefix is the key of an indexed message up to its list name: `llm.input_messages`, `gen_ai.prompt`.
func indexedPrefix(key string) string {
	segments := strings.Split(key, ".")
	for i, s := range segments {
		if i > 0 && strings.Trim(s, "0123456789") == "" {
			return strings.Join(segments[:i], ".")
		}
	}
	return key
}

// eventTexts is the event texts of a role, in the order of their events.
func eventTexts(rows []*textRow, role semconv.TextRole) found {
	speakers := map[string]string{}
	for _, e := range semconv.EventTextsOf(role) {
		speakers[e.Key] = e.Speaker
	}
	var mine []*textRow
	for _, r := range rows {
		if _, ok := speakers[semconv.NormalizeKey(r.Key)]; ok && r.Location == ingest.LocationEvent {
			mine = append(mine, r)
		}
	}
	mine = latestCopy(mine)
	sort.SliceStable(mine, func(i, j int) bool { return mine[i].Position < mine[j].Position })
	f := found{}
	for _, r := range mine {
		f.parts = append(f.parts, textPart{speaker: speakers[semconv.NormalizeKey(r.Key)], row: r, replies: role == semconv.TextOutput})
	}
	if len(mine) > 0 {
		f.label = mine[0].Key
	}
	return f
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

// withinBudget is the ids of the rows whose values fit in the text of one response, in order (each value counted once).
func withinBudget(rows []*textRow) map[int64]bool {
	ids := map[int64]bool{}
	budget := int64(maxResponseTextBytes)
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
	base := TextValue{Key: &r.Key, Bytes: &r.Bytes, ReceivedAt: &at, event: r.Location == ingest.LocationEvent}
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

// assembledView is a text of many parts: one block per part (`speaker: content`), blocks separated by a blank line. It is
// shown only when every content is there; else it has the state of the first part that is not.
func assembledView(f found, values map[int64]string, fetched map[int64]bool) TextValue {
	var blocks []string
	texts := slices.DeleteFunc(slices.Clone(f.parts), func(p textPart) bool { return p.bare })
	truncated := slices.ContainsFunc(texts, func(p textPart) bool { return p.row.Truncated })
	base := assembledBase(f.label, f.parts, texts)
	// Messages with no content still expire, as their role rows do.
	if len(texts) == 0 && f.parts[0].row.Expired {
		base.State = "expired"
		return base
	}
	for _, p := range texts {
		content, ok := values[p.row.ID]
		if !ok {
			missing := textView(found{row: p.row}, values, fetched)
			base.State = missing.State
			return base
		}
		if p.continues && len(blocks) > 0 {
			blocks[len(blocks)-1] += "\n" + content
			continue
		}
		if speaker := p.speakerName(values); speaker != "" {
			content = speaker + ": " + content
		}
		blocks = append(blocks, content)
	}
	text := strings.Join(blocks, "\n\n")
	base.Text, base.State = &text, "stored"
	if truncated || f.incomplete {
		base.State, base.KeptBytes = "truncated", storedBytes(texts, values)
	}
	return base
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

// answer is the text of an answer, read out of the messages that hold it.
func (s shownTexts) answer(f found) TextValue { return s.plain(f, messageValue.answer, true) }

// plain is the text of a role. latest is for events only: the latest output event that can be read decides, also when its
// text is empty (the earlier ones are history). Indexed messages on the span are read as one list.
func (s shownTexts) plain(f found, role func(messageValue) (string, bool), latest bool) TextValue {
	if s.original {
		return s.text(f)
	}
	if len(f.parts) > 0 {
		return s.assembledPlain(f, role, latest)
	}
	return plainText(s.text(f), role)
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
			if !p.bare {
				texts = append(texts, toolText(s.values[p.row.ID], s.cutRow(p.row, s.values[p.row.ID])))
			}
		}
		text = strings.Join(texts, "\n\n")
	}
	v.cleaned = text != *v.Text
	v.Text = &text
	return v
}

// assembledPlain is the question or the answer of a text of many parts (an event or an indexed message each): the
// parts are read as the messages of the speaker they are stored under, and the role is read out of them. With no part
// that says what it is, the parts are shown as they were joined. With latest, events are read from the last: the
// first that can be read decides, also with no text, and when none can the text is empty. Indexed messages are one
// list, read whole.
func (s shownTexts) assembledPlain(f found, role func(messageValue) (string, bool), latest bool) TextValue {
	v := s.text(f)
	if v.Text == nil {
		return v
	}
	joined := *v.Text
	text := strings.TrimSpace(joined)
	var picked string
	var read bool
	if latest && areEvents(f.parts) {
		_, picked = s.latestRead(f.parts, role)
		read = true
	} else {
		picked, read = s.readParts(f.parts, role)
	}
	// A text the messages hold nothing of for the role is empty: it is not shown as the messages are stored.
	if read {
		text = picked
	}
	v.cleaned = text != joined
	if text == "" && v.State == "stored" {
		v.State = stateNoText
	}
	v.Text = &text
	return v
}

// byMessage is the parts grouped by the message they belong to.
func byMessage(parts []textPart) [][]textPart {
	var out [][]textPart
	for _, p := range parts {
		if p.continues && len(out) > 0 {
			out[len(out)-1] = append(out[len(out)-1], p)
			continue
		}
		out = append(out, []textPart{p})
	}
	return out
}

// areEvents is whether the parts of an assembled text are events, not the indexed messages of a span.
func areEvents(parts []textPart) bool {
	return len(parts) > 0 && parts[0].row.Location == ingest.LocationEvent
}

// readParts is the text of a role in the parts of an assembled text; ok is false when no part says what it is.
func (s shownTexts) readParts(parts []textPart, role func(messageValue) (string, bool)) (string, bool) {
	messages, said := s.partMessages(parts)
	if !said {
		return "", false
	}
	return pickMessage(messages, role), true
}

// latestRead is the latest part of events that decides: one that was cut, whatever it gives, or one that can be read,
// with a message that has text, reasoning or a tool call. Also its text for a role; at is -1 when a value was not read
// or none decides. It is the one rule of the event that decides an answer and its reasoning.
func (s shownTexts) latestRead(parts []textPart, role func(messageValue) (string, bool)) (at int, text string) {
	for _, p := range parts {
		if _, ok := s.values[p.row.ID]; !ok {
			return -1, ""
		}
	}
	for i := range slices.Backward(parts) {
		messages, _ := s.partMessages(parts[i : i+1])
		if parts[i].row.Truncated || slices.ContainsFunc(messages, message.says) {
			return i, pickMessage(messages, role)
		}
	}
	return -1, ""
}

// partMessages is the parts of an assembled text as messages, in order; said is false when no part says what it is: a
// recognised structure, a speaker, an indexed message or an output event.
func (s shownTexts) partMessages(parts []textPart) (messages []message, said bool) {
	for _, group := range byMessage(parts) {
		read, saidGroup := s.oneMessage(group)
		messages, said = append(messages, read...), said || saidGroup
	}
	return messages, said
}

// speaker is the speaker of a part as a role.
func (s shownTexts) speaker(p textPart) string {
	return strings.ToLower(strings.TrimSpace(p.speakerName(s.values)))
}

// oneMessage is partMessages for the parts of one message: its content parts are one text, a line each. A message with a
// speaker is one also when nothing is read of it: an earlier one of the person is not taken in its place.
func (s shownTexts) oneMessage(group []textPart) (messages []message, said bool) {
	for _, p := range group {
		read, saidPart := s.onePart(p)
		for i := range read {
			read[i].cut = p.row.Truncated
		}
		messages, said = append(messages, read...), said || saidPart
	}
	speaker := s.speaker(group[0])
	if len(group) > 1 && len(messages) > 0 && speaker != "" {
		messages = []message{spokenBy(speaker, messages)}
	}
	if len(messages) == 0 && speaker != "" {
		messages = []message{{role: speaker}}
	}
	return messages, said
}

// onePart is partMessages for one part. A quoted string is the string, and a value of an attribute of messages that
// gives none says nothing, as in a whole attribute.
func (s shownTexts) onePart(p textPart) (messages []message, said bool) {
	speaker := s.speaker(p)
	raw, event := s.values[p.row.ID], p.row.Location == ingest.LocationEvent
	switch {
	case p.bare:
		return nil, true
	case p.reasoning:
		m := message{role: speaker}
		add(&m.thinking, raw)
		return []message{m}, true
	}
	value, quoted := quotedString(raw, p.row.Truncated)
	var parsed messageValue
	var ok bool
	if !quoted {
		value = raw
		parsed, ok = readMessageValue(p.row.Key, raw, p.row.Truncated, event)
	}
	said = !event || speaker != "" || p.replies || quoted || ok
	switch {
	// An indexed message with no role is nobody's: it is left out.
	case !event && speaker == "":
		return nil, said
	// The end of a cut history is lost: its last message is not known.
	case ok && !p.replies && indexedOf(p.row.Key) != semconv.TextOutput && (speaker == "" || message{role: speaker}.isPerson()) && parsed.cutList():
		return []message{{lost: true}}, true
	case len(parsed.messages) > 0 && speaker == "":
		return parsed.messages, true
	case len(parsed.messages) > 0:
		return []message{spokenBy(speaker, parsed.messages)}, true
	// Neither an attribute of messages, an indexed message nor an output event shows as text a value that holds none.
	case ok, (!event || p.replies || message{role: speaker}.isPerson()) && isEmptyJSON(raw):
		return nil, said
	}
	m := message{role: speaker}
	if speaker == "" && p.replies {
		m.role = "assistant"
	}
	add(&m.text, value)
	return []message{m}, said
}

// spokenBy is the messages read out of content stored under a speaker as one: the speaker wrote all of it, whoever the
// value says did.
func spokenBy(speaker string, read []message) message {
	m := message{role: speaker}
	for _, b := range read {
		for _, i := range b.marks {
			m.marks = append(m.marks, len(m.text)+i)
		}
		m.results = m.results || b.results
		m.unknown = m.unknown || b.unknown
		m.text = append(m.text, b.text...)
		m.thinking = append(m.thinking, b.thinking...)
		m.callLines = append(m.callLines, b.callLines...)
		m.calls = m.calls || b.calls
		m.redacted = m.redacted || b.redacted
		m.lost = m.lost || b.lost
		m.cut = m.cut || b.cut
	}
	return m
}

// isEmptyJSON is whether a value is a JSON list or object with nothing in it.
func isEmptyJSON(value string) bool {
	switch v, _ := decodeStructured(value); v := v.(type) {
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	}
	return false
}

// pickMessage is the text of a role among messages: read out of them when one says who wrote it, else the last text.
func pickMessage(messages []message, role func(messageValue) (string, bool)) string {
	if slices.ContainsFunc(messages, func(m message) bool { return m.role != "" || m.lost }) {
		// Messages that are read, not a value that may hold them: the text of the role stands.
		text, _ := role(messageValue{messages: messages})
		return text
	}
	for _, m := range slices.Backward(messages) {
		if len(m.text) > 0 {
			return strings.Join(m.text, "\n")
		}
	}
	return ""
}

// plainText is the text of a role. Messages with no text for it are an empty one that says so.
func plainText(v TextValue, role func(messageValue) (string, bool)) TextValue {
	if v.Text == nil {
		return v
	}
	text := readRole(*v.Key, *v.Text, v.State == stateTruncated, v.event, role)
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

// thinking is the reasoning the messages of these rows hold and that of the output the answer comes from, each part
// once: not_received when they hold none, and not_shown when a row that can hold some was left unread.
func (s shownTexts) thinking(rows []*textRow, answer found) TextValue {
	out := reasoning{value: TextValue{State: stateNotReceived}, seen: map[string]bool{}}
	for _, r := range rows {
		v := s.text(found{row: r})
		out.add(v, rowReasoning(v))
	}
	for _, p := range s.answerParts(answer) {
		messages, _ := s.partMessages([]textPart{p})
		out.add(s.text(found{row: p.row}), messageValue{messages: messages}.thinking())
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

// answerParts is the parts of an assembled answer that are its output: the event that decides it, never the history
// before it, or every indexed message.
func (s shownTexts) answerParts(answer found) []textPart {
	if !areEvents(answer.parts) {
		return answer.parts
	}
	if at, _ := s.latestRead(answer.parts, messageValue.answer); at >= 0 {
		return answer.parts[at : at+1]
	}
	return nil
}

// rowReasoning is the reasoning the value of one row holds.
func rowReasoning(v TextValue) []string {
	if v.Text == nil {
		return nil
	}
	if semconv.NormalizeKey(*v.Key) == reasoningKey {
		var parts []string
		add(&parts, *v.Text)
		return parts
	}
	messages, ok := readMessageValue(*v.Key, *v.Text, v.State == stateTruncated, v.event)
	if !ok {
		return nil
	}
	return messages.thinking()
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

// add adds the reasoning parts read out of a text, keeping the value of one that held some not met before.
func (r *reasoning) add(v TextValue, parts []string) {
	if v.Text == nil {
		if v.State == "not_shown" && len(r.parts) == 0 {
			r.value.State = v.State
		}
		return
	}
	held := len(r.parts)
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
	if len(r.parts) > held {
		r.sources = append(r.sources, *v.Text)
		r.extracted = r.extracted || semconv.NormalizeKey(*v.Key) != reasoningKey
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
