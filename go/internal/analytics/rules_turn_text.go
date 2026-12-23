package analytics

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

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
	// maxItemRows is the item text rows read for one turn; items past it are not shown.
	maxItemRows = maxTextCalls * maxItemsPerCall
	// fallbackRows is the rows read to find the first input and the last output of the turn's own spans: the rows of one
	// copy of a span, which holds at most 256 rows.
	fallbackRows = 257
	// maxResponseTextBytes is the text a response holds; values past it are not shown.
	maxResponseTextBytes = 2 * 1024 * 1024
	// maxValueBytes is the largest value one row holds (the per-attribute cap of ingestion).
	maxValueBytes = 64 * 1024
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
	State      string  `json:"state" enum:"stored,truncated,expired,over_cap,not_received,not_shown"`
	Text       *string `json:"text" nullable:"true"`
	Key        *string `json:"key" nullable:"true"`
	Bytes      *int32  `json:"bytes" nullable:"true"`
	ReceivedAt *string `json:"receivedAt" nullable:"true" format:"date-time"`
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
	ToolCalls          []ToolCallText `json:"toolCalls"`
	ToolCallsTruncated bool           `json:"toolCallsTruncated"`
}

// textRow is a text row without its value.
type textRow struct {
	ID          int64
	Seq         int64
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
}

// speakerName is the speaker of a part: the value of its role row when it has one, else its fixed speaker.
func (p textPart) speakerName(values map[int64]string) string {
	if p.speakerRow != nil {
		if v, ok := values[p.speakerRow.ID]; ok {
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
	// plain is the text of the stored value that is shown (see plainKind); the stored value when plainNone.
	plain plainKind
	// ownSpans is set when the text is the turn span's own (not one of its model calls): when it holds no user or assistant
	// text, the model calls of the turn are read for it.
	ownSpans bool
}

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
		if _, _, _, indexed := semconv.ParseIndexedMessageKey(r.Key); indexed || r.Location == ingest.LocationEvent {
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

// pickRole is the input or the output of a span, first of: a whole-text key (the first of the list that is there); the
// indexed messages; the event texts; the omitted marker when it stands for one of these. The assembled texts come from
// the latest copy of the span that has them.
func pickRole(sr *spanRows, role semconv.TextRole) found {
	if sr == nil {
		return found{}
	}
	for _, k := range semconv.TextKeys(role) {
		if r, ok := sr.keyed[k]; ok {
			return found{row: r}
		}
	}
	marker := sr.keyed[ingest.OmittedTextKey]
	omitted := func(match func(key string) bool) bool {
		return marker != nil && slices.ContainsFunc(marker.OmittedKeys, match)
	}
	indexedOmitted := omitted(func(k string) bool { return indexedOf(k) == role })
	eventOmitted := omitted(func(k string) bool { return semconv.IsEventTextKey(role, k) })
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
	return found{}
}

// indexedOf is the role of an indexed message key, or "".
func indexedOf(key string) semconv.TextRole {
	role, _, _, _ := semconv.ParseIndexedMessageKey(key)
	return role
}

// latestCopy is the rows of the newest copy (seq) of the span among rows.
func latestCopy(rows []*textRow) []*textRow {
	if len(rows) == 0 {
		return nil
	}
	newest := slices.MaxFunc(rows, func(a, b *textRow) int { return int(a.Seq - b.Seq) }).Seq
	return slices.DeleteFunc(slices.Clone(rows), func(r *textRow) bool { return r.Seq != newest })
}

// indexedMessages is the messages of a role in index order, each as its content with its role; empty when there are no
// contents. A message without a content row is left out.
func indexedMessages(rows []*textRow, role semconv.TextRole) found {
	var mine []*textRow
	for _, r := range rows {
		if kind, _, _, ok := semconv.ParseIndexedMessageKey(r.Key); ok && kind == role && r.Location == ingest.LocationSpan {
			mine = append(mine, r)
		}
	}
	contents, roles := map[int]*textRow{}, map[int]*textRow{}
	for _, r := range latestCopy(mine) {
		_, index, field, _ := semconv.ParseIndexedMessageKey(r.Key)
		if field == semconv.MessageContent {
			contents[index] = r
		} else {
			roles[index] = r
		}
	}
	order := make([]int, 0, len(contents))
	for i := range contents {
		order = append(order, i)
	}
	sort.Ints(order)
	f := found{}
	for _, i := range order {
		f.parts = append(f.parts, textPart{speakerRow: roles[i], row: contents[i]})
	}
	if len(order) > 0 {
		f.label = indexedPrefix(contents[order[0]].Key)
	}
	return f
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
		f.parts = append(f.parts, textPart{speaker: speakers[semconv.NormalizeKey(r.Key)], row: r})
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

// fitBudget is the ids of the rows whose values fit in budget bytes, in order (each value counted once), and the budget
// left.
func fitBudget(rows []*textRow, budget int64) (map[int64]bool, int64) {
	ids := map[int64]bool{}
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
	return ids, budget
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
	if len(f.parts) > 0 {
		return assembledView(f, values, fetched)
	}
	if f.row == nil && !f.unread {
		return TextValue{State: "not_received"}
	}
	if f.unread {
		return TextValue{State: "not_shown"}
	}
	r := f.row
	at := wire.ISO(r.ReceivedAt)
	base := TextValue{Key: &r.Key, Bytes: &r.Bytes, ReceivedAt: &at}
	if text, ok := values[r.ID]; ok {
		text = plainText(f.plain, text)
		base.Text = &text
		base.State = "stored"
		if r.Truncated {
			base.State = "truncated"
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
	var size int64
	var at time.Time
	truncated := false
	for _, p := range f.parts {
		size += int64(p.row.Bytes)
		if p.row.ReceivedAt.After(at) {
			at = p.row.ReceivedAt
		}
		truncated = truncated || p.row.Truncated
	}
	label, bytes, received := f.label, int32(min(size, math.MaxInt32)), wire.ISO(at)
	base := TextValue{Key: &label, Bytes: &bytes, ReceivedAt: &received}
	for _, p := range f.parts {
		content, ok := values[p.row.ID]
		if !ok {
			missing := textView(found{row: p.row}, values, fetched)
			base.State = missing.State
			return base
		}
		if speaker := p.speakerName(values); speaker != "" {
			content = speaker + ": " + content
		}
		blocks = append(blocks, content)
	}
	text := strings.Join(blocks, "\n\n")
	text = plainAssembledText(f, values, text)
	base.Text, base.State = &text, "stored"
	if truncated || f.incomplete {
		base.State = "truncated"
	}
	return base
}

// holdsPlain reports whether a found text holds the text of its kind, from the values fetched. A text whose value is not
// there (expired, not fetched) counts as holding it: the state says why it is not shown.
func holdsPlain(f found, values map[int64]string) bool {
	if len(f.parts) == 0 {
		if f.row == nil {
			return false
		}
		raw, ok := values[f.row.ID]
		return !ok || hasPlainText(f.plain, raw)
	}
	var speakers, contents []string
	for _, p := range f.parts {
		raw, ok := values[p.row.ID]
		if !ok {
			return true
		}
		speakers, contents = append(speakers, p.speakerName(values)), append(contents, raw)
	}
	return plainAssembledHas(f.plain, speakers, contents)
}

// plainAssembledText is the text an assembled text shows: the plain text of its kind, else joined as stored (trimmed for
// a question or an answer).
func plainAssembledText(f found, values map[int64]string, joined string) string {
	if f.plain == plainNone {
		return joined
	}
	var speakers, contents []string
	for _, p := range f.parts {
		speakers, contents = append(speakers, p.speakerName(values)), append(contents, values[p.row.ID])
	}
	if plain, ok := assembledPlain(f.plain, speakers, contents); ok {
		return plain
	}
	if f.plain == plainTool {
		return joined
	}
	return strings.TrimSpace(joined)
}
