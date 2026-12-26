package analytics

import (
	"cmp"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// Which stored texts of a span are its input or its output, and which of two spans speaks for a turn: the turn span or
// one of the turn's own LLM spans. Pure.

// sourceRank is how sure a text of a span is that it holds the messages of its role. It orders the turn span against the
// turn's own spans (see chooseSide).
type sourceRank int

const (
	rankNone sourceRank = iota
	// rankDocumented is a text of a known message format, or what says that such a text was not kept.
	rankDocumented
	// rankRawText is a raw value that is plain text or a JSON string: what the application wrote.
	rankRawText
	// rankRawStructured is a raw value that is a JSON object or list: data of a framework, or a request.
	rankRawStructured
	// rankWeak is indexed messages with no content to show.
	rankWeak
	// rankStepList is a list of messages of a turn span that is not a model call, in a turn with its own LLM spans.
	rankStepList
)

// partKindName is what a part of an assembled text is.
type partKindName int

const (
	// partContent is a text of its message, and partReasoning one that holds reasoning.
	partContent partKindName = iota
	partReasoning
	// partBare is an indexed message with no content (an image or a file alone): row is its role row.
	partBare
	// partCall says that its message calls a tool: its value is not read.
	partCall
	// partCallList is the list of the tool calls of a reply: read for its call lines, and no text of its own.
	partCallList
	// partOmitted stands for a content the row caps left out: row is the marker.
	partOmitted
)

// textPart is one block of an assembled text: a message or an event. The speaker comes from a row (the role of an
// indexed message) or is fixed (an event).
type textPart struct {
	speaker    string
	speakerRow *textRow
	row        *textRow
	kind       partKindName
	// continues is true for a further part of the message of the part before it.
	continues bool
}

// read is whether the value of the part is needed.
func (p textPart) read() bool { return p.content() || p.kind == partBare || p.kind == partCallList }

// content is whether the value of the part is shown.
func (p textPart) content() bool { return p.kind == partContent || p.kind == partReasoning }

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
	rank   sourceRank
	// ofOwn is true for a text of one of the turn's own spans.
	ofOwn bool
	// ofStepCall is true for the output of a model call of a turn whose span is not one: an answer that only calls
	// tools is then not found.
	ofStepCall bool
	// otherwise is, on such an output, the raw value of the turn span: it is the answer when the call only called tools,
	// unless it is a message dump of a framework.
	otherwise *found
	// next is the text that comes after this one in the order of the turn, for one that does not settle the question.
	next *found
}

// chain links texts in their order.
func chain(texts []found) found {
	var out found
	for i, f := range slices.Backward(texts) {
		if i+1 < len(texts) {
			next := out
			f.next = &next
		}
		out = f
	}
	return out
}

// after is the texts that follow one.
func (f found) after() found {
	if f.next == nil {
		return found{}
	}
	return *f.next
}

// empty is a text with nothing to show: no row, no part, and nothing left unread.
func (f found) empty() bool { return f.row == nil && len(f.parts) == 0 }

// rows is every row the text needs a value of.
func (f found) rows() []*textRow {
	var out []*textRow
	if f.otherwise != nil {
		out = f.otherwise.rows()
	}
	if len(f.parts) == 0 {
		return append([]*textRow{f.row}, out...)
	}
	for _, p := range f.parts {
		out = append(out, p.speakerRow)
		if p.read() {
			out = append(out, p.row)
		}
	}
	return out
}

type keyedRows map[string]*textRow

// spanRows is the text rows of one span: its span and status texts by key (the latest copy of a span sent twice wins) and
// the rows of indexed messages, their calls and events, which come in many per key, in order received.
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
		_, indexed := semconv.ParseIndexedMessageKey(r.Key)
		_, call := semconv.ParseCallKey(r.Key)
		if indexed || call || r.Location == ingest.LocationEvent {
			sr.multi = append(sr.multi, r)
		} else {
			sr.keyed[semconv.NormalizeKey(r.Key)] = r
		}
	}
	return out
}

// latestCopy is the rows of the newest copy (seq) of the span among rows.
func latestCopy(rows []*textRow) []*textRow {
	if len(rows) == 0 {
		return nil
	}
	newest := slices.MaxFunc(rows, func(a, b *textRow) int { return int(a.Seq - b.Seq) }).Seq
	return slices.DeleteFunc(slices.Clone(rows), func(r *textRow) bool { return r.Seq != newest })
}

// The families of indexed messages: those of OpenInference and the legacy ones.
var indexedFamilies = map[semconv.TextRole][2]string{
	semconv.TextInput:  {"llm.input_messages", "gen_ai.prompt"},
	semconv.TextOutput: {"llm.output_messages", "gen_ai.completion"},
}

// indexedText is the indexed messages of one family of a span.
type indexedText struct {
	f found
	// content is true when a message has a content to show: without one the family is not the text of the span, unless
	// it has no other.
	content bool
}

// indexedRows is the rows of one indexed message: its role, its contents by their place (-1 for the content of the
// message itself), the places that hold reasoning, whether it calls a tool and the omitted marker when a content of it
// was left out.
type indexedRows struct {
	role      *textRow
	contents  map[int]*textRow
	reasoning map[int]bool
	call      *textRow
	omitted   *textRow
}

// indexedRowsOf is the rows of the indexed messages of one family, by message index.
func (sr *spanRows) indexedRowsOf(family string) map[int]*indexedRows {
	var mine []*textRow
	for _, r := range sr.multi {
		if r.Location == ingest.LocationSpan && strings.HasPrefix(semconv.NormalizeKey(r.Key), family+".") {
			mine = append(mine, r)
		}
	}
	messages := map[int]*indexedRows{}
	for _, r := range latestCopy(mine) {
		if k, ok := semconv.ParseCallKey(r.Key); ok {
			messageAt(messages, k.Index).call = r
			continue
		}
		k, ok := semconv.ParseIndexedMessageKey(r.Key)
		if !ok {
			continue
		}
		switch m := messageAt(messages, k.Index); k.Field {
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

// messageAt is the message of an index, added when it is not there.
func messageAt(messages map[int]*indexedRows, index int) *indexedRows {
	if messages[index] == nil {
		messages[index] = &indexedRows{contents: map[int]*textRow{}, reasoning: map[int]bool{}}
	}
	return messages[index]
}

// indexedOf is the messages of one family of a role in index order. ok is false when the span has none, or only rows of
// OpenInference 0.7, which name no role: they copy a request that the raw value holds.
func (sr *spanRows) indexedOf(role semconv.TextRole, family string) (indexedText, bool) {
	messages := sr.indexedRowsOf(family)
	if len(messages) == 0 {
		return indexedText{}, false
	}
	out := sr.indexedParts(role, family, messages)
	// Messages with no role at all are a copy of the raw value: they are read only where there is none.
	if strings.HasPrefix(family, "llm.") && !sr.namesRoles(family, messages) {
		out.content = false
	}
	return out, true
}

// namesRoles is whether a message has a role row, or the omitted marker names a role of the family.
func (sr *spanRows) namesRoles(family string, messages map[int]*indexedRows) bool {
	for _, m := range messages {
		if m.role != nil {
			return true
		}
	}
	marker := sr.keyed[ingest.OmittedTextKey]
	return marker != nil && slices.ContainsFunc(marker.OmittedKeys, func(key string) bool {
		k, ok := semconv.ParseIndexedMessageKey(key)
		return ok && k.Field == semconv.MessageRole && strings.HasPrefix(semconv.NormalizeKey(key), family+".")
	})
}

// omittedOf adds to the messages the contents of the family the omitted marker names; true when there are some.
func (sr *spanRows) omittedOf(family string, messages map[int]*indexedRows) (left bool) {
	marker := sr.keyed[ingest.OmittedTextKey]
	if marker == nil {
		return false
	}
	for _, key := range marker.OmittedKeys {
		k, ok := semconv.ParseIndexedMessageKey(key)
		if !ok || !strings.HasPrefix(semconv.NormalizeKey(key), family+".") {
			continue
		}
		left = true
		if m := messageAt(messages, k.Index); k.Field == semconv.MessageContent || m.role == nil {
			m.omitted = marker
		}
	}
	return left
}

func (sr *spanRows) indexedParts(role semconv.TextRole, family string, messages map[int]*indexedRows) indexedText {
	out := indexedText{}
	contents := false
	for _, m := range messages {
		for _, r := range m.contents {
			contents, out.content = true, out.content || role == semconv.TextInput || r.Bytes > 0
		}
	}
	out.f.incomplete = sr.omittedOf(family, messages)
	// With every content left out, the omitted marker stands for the messages.
	if out.f.incomplete && !contents {
		return indexedText{}
	}
	for _, i := range slices.Sorted(maps.Keys(messages)) {
		parts := messages[i].parts(role)
		if out.f.label == "" && len(parts) > 0 && parts[0].kind != partOmitted {
			out.f.label = indexedPrefix(parts[0].row.Key)
		}
		out.f.parts = append(out.f.parts, parts...)
	}
	return out
}

// parts is the parts of one indexed message: its contents by their place (or the bare part of an input one with none),
// then what else is said of it.
func (m *indexedRows) parts(role semconv.TextRole) []textPart {
	var parts []textPart
	add := func(kind partKindName, row *textRow) {
		parts = append(parts, textPart{speakerRow: m.role, row: row, kind: kind, continues: len(parts) > 0})
	}
	for _, place := range slices.Sorted(maps.Keys(m.contents)) {
		kind := partContent
		if m.reasoning[place] {
			kind = partReasoning
		}
		add(kind, m.contents[place])
	}
	if len(parts) == 0 && m.role != nil && role == semconv.TextInput && m.omitted == nil {
		add(partBare, m.role)
	}
	if m.call != nil {
		add(partCall, m.call)
	}
	if m.omitted != nil {
		add(partOmitted, m.omitted)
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

// eventTexts is the event texts of a role, in the order of their events, with what the omitted marker says is left out.
func (sr *spanRows) eventTexts(role semconv.TextRole) found {
	speakers := map[string]string{}
	for _, e := range semconv.EventTextsOf(role) {
		speakers[e.Key] = e.Speaker
	}
	var mine []*textRow
	for _, r := range sr.multi {
		if _, ok := speakers[semconv.NormalizeKey(r.Key)]; r.Location == ingest.LocationEvent && (ok || semconv.IsCallEventKey(role, r.Key)) {
			mine = append(mine, r)
		}
	}
	mine = latestCopy(mine)
	sortEvents(mine)
	f := found{}
	for i, r := range mine {
		part := textPart{speaker: speakers[semconv.NormalizeKey(r.Key)], row: r, continues: i > 0 && mine[i-1].Position == r.Position}
		switch {
		case semconv.IsCallEventKey(role, r.Key):
			part.speaker, part.kind = "assistant", callPart(role)
		case f.label == "":
			f.label = r.Key
		}
		f.parts = append(f.parts, part)
	}
	f.callsOnly()
	// Calls of the input with no text beside them are not a text.
	if f.label == "" {
		return found{}
	}
	sr.omittedEvents(role, speakers, &f)
	return f
}

// callPart is the kind of the tool calls of an event: those of a reply are read, to show their lines.
func callPart(role semconv.TextRole) partKindName {
	if role == semconv.TextOutput {
		return partCallList
	}
	return partCall
}

// callsOnly makes the calls of a reply with no text beside them its text.
func (f *found) callsOnly() {
	if f.label != "" {
		return
	}
	for i, p := range f.parts {
		if p.kind == partCallList {
			f.parts[i].kind, f.label = partContent, p.row.Key
		}
	}
}

// sortEvents puts the texts of events in the order of the events, and those of the choices of a reply in the order they
// were stored, which is that of their `index`.
func sortEvents(rows []*textRow) {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Position < rows[j].Position })
	var places []int
	var choices []*textRow
	for i, r := range rows {
		if strings.HasPrefix(semconv.NormalizeKey(r.Key), "gen_ai.choice.") {
			places, choices = append(places, i), append(choices, r)
		}
	}
	slices.SortStableFunc(choices, func(a, b *textRow) int { return cmp.Compare(a.ID, b.ID) })
	for n, at := range places {
		rows[at] = choices[n]
	}
}

// omittedEvents adds to the event texts those the omitted marker names: before the events from the position of the
// marker on, which are later messages (a marker with no position, after all).
func (sr *spanRows) omittedEvents(role semconv.TextRole, speakers map[string]string, f *found) {
	marker := sr.keyed[ingest.OmittedTextKey]
	if marker == nil {
		return
	}
	at := len(f.parts)
	if role == semconv.TextInput && marker.Position > 0 {
		if later := slices.IndexFunc(f.parts, func(p textPart) bool { return p.row.Position >= marker.Position }); later >= 0 {
			at = later
		}
	}
	var omitted []textPart
	for _, key := range marker.OmittedKeys {
		if speaker, ok := speakers[semconv.NormalizeKey(key)]; ok && semconv.IsEventTextKey(role, key) {
			omitted = append(omitted, textPart{speaker: speaker, row: marker, kind: partOmitted})
			f.incomplete = true
		}
	}
	f.parts = slices.Insert(f.parts, at, omitted...)
}

// rawVocabulary is whether the value of a whole-text key is not of a message format by itself.
func rawVocabulary(key string) bool {
	v := semconv.SourceOf(key).Vocabulary
	return v == semconv.VocabularyRaw || v == semconv.VocabularyDump
}

// keyedOf is the whole texts of a role the span has, in the order of the key table.
func (sr *spanRows) keyedOf(role semconv.TextRole, raw bool) []found {
	var out []found
	for _, k := range semconv.TextKeys(role) {
		r, ok := sr.keyed[k]
		if !ok || rawVocabulary(k) != raw {
			continue
		}
		rank := rankDocumented
		if raw {
			rank = rankRawText
			if r.Structured {
				rank = rankRawStructured
			}
		}
		out = append(out, found{row: r, rank: rank})
	}
	return out
}

// textsOf is every text of a role the span has, the one that is its input or output first: the OpenInference messages,
// the whole texts of a message format, the legacy indexed messages, the event texts, the raw values, and last the
// indexed messages with no content.
func (sr *spanRows) textsOf(role semconv.TextRole) []found {
	if sr == nil {
		return nil
	}
	var documented, legacy, weak []found
	for i, family := range indexedFamilies[role] {
		t, ok := sr.indexedOf(role, family)
		switch {
		case !ok || len(t.f.parts) == 0:
		case !t.content:
			t.f.rank = rankWeak
			weak = append(weak, t.f)
		case i == 0:
			t.f.rank = rankDocumented
			documented = append(documented, t.f)
		default:
			t.f.rank = rankDocumented
			legacy = append(legacy, t.f)
		}
	}
	out := slices.Concat(documented, sr.keyedOf(role, false), legacy)
	if events := sr.eventTexts(role); len(events.parts) > 0 {
		events.rank = rankDocumented
		out = append(out, events)
	}
	return slices.Concat(out, sr.keyedOf(role, true), weak)
}

// pickRole is the input or the output of a span: the first of its texts (see textsOf), else the omitted marker when it
// stands for one of them, else what says there was an output with no text.
func pickRole(sr *spanRows, role semconv.TextRole) found {
	if texts := sr.textsOf(role); len(texts) > 0 {
		return chain(texts)
	}
	if sr == nil {
		return found{}
	}
	if marker := sr.keyed[ingest.OmittedTextKey]; marker != nil && slices.ContainsFunc(marker.OmittedKeys, func(key string) bool {
		return keyOfRole(key, role)
	}) {
		return found{row: marker, rank: rankDocumented}
	}
	// An output that only reasons has an empty text, which is not the same as a text that was never received.
	if r, ok := sr.keyed[reasoningKey]; ok && role == semconv.TextOutput {
		return found{row: r, silent: true, rank: rankDocumented}
	}
	return found{}
}

// pickTool is the input or the result of a tool call: the first whole text in the order of the key table, whatever its
// format, else as pickRole.
func pickTool(sr *spanRows, role semconv.TextRole) found {
	if sr != nil {
		for _, k := range semconv.TextKeys(role) {
			if r, ok := sr.keyed[k]; ok {
				return found{row: r}
			}
		}
	}
	return pickRole(sr, role)
}

// needsOwn is whether the turn's own spans can give a better text than the turn span did: it gave none, or a raw value
// that is not plain text, or indexed messages with nothing to show.
func needsOwn(root found) bool { return root.rank != rankDocumented && root.rank != rankRawText }

// The precedence of a text by the span it is of, best first.
var (
	rootOrder = map[sourceRank]int{rankDocumented: 1, rankRawText: 2, rankStepList: 4, rankRawStructured: 5, rankWeak: 7, rankNone: 9}
	ownOrder  = map[sourceRank]int{rankDocumented: 3, rankRawText: 6, rankRawStructured: 6, rankWeak: 8, rankNone: 9}
)

// isStep is whether a turn is one whose span is not a model call and that has its own LLM spans.
func isStep(view TurnView, own turnSpans) bool {
	s := view.Trace.ByID[view.SpanID]
	return len(own.SpanIDs) > 0 && (s == nil || s.LlmOperation == nil)
}

// isList is whether a text of a known format is a list of messages, or what stands for one: not a plain text, nor the
// value of a framework.
func (f found) isList() bool {
	if f.row == nil {
		return true
	}
	v := semconv.SourceOf(f.row.Key).Vocabulary
	return v != semconv.VocabularyText && v != semconv.VocabularyBareList
}

// stepTexts is the texts of the turn span of a step turn: its lists of messages do not decide over those of its model
// calls, and come after its plain texts.
func stepTexts(f found) found {
	var texts []found
	for t := f; !t.empty(); t = t.after() {
		text := t
		text.next = nil
		if text.rank == rankDocumented && text.isList() {
			text.rank = rankStepList
		}
		texts = append(texts, text)
	}
	if len(texts) == 0 {
		return f
	}
	slices.SortStableFunc(texts, func(a, b found) int { return cmp.Compare(rootOrder[a.rank], rootOrder[b.rank]) })
	return chain(texts)
}

// onlyCalls is whether the parts of a text say that tools are called and have no content.
func (f found) onlyCalls() bool {
	return slices.ContainsFunc(f.parts, func(p textPart) bool { return p.kind == partCall }) &&
		!slices.ContainsFunc(f.parts, func(p textPart) bool { return p.content() && p.row.Bytes > 0 })
}

// stepAnswer is the output of the last model call of a step turn, root being the texts of the turn span. Indexed
// messages that only call tools are what that call said, and come before its raw value.
func stepAnswer(own, root found) found {
	for t := own; !t.empty() && t.rank != rankDocumented; t = t.after() {
		if t.rank == rankWeak && t.onlyCalls() {
			own, own.rank, own.next = t, rankDocumented, nil
			break
		}
	}
	own.ofStepCall, own.otherwise = true, rawValue(root)
	return own
}

// rawValue is the first raw value among texts, or nil.
func rawValue(f found) *found {
	for t := f; !t.empty(); t = t.after() {
		if t.rank == rankRawText || t.rank == rankRawStructured {
			t.next = nil
			return &t
		}
	}
	return nil
}

// chooseSide is the texts of a turn, from those of its turn span and of one of its own LLM spans, in the order of the
// turn: a documented one of the turn span, its raw plain text, a documented one of the own span, the raw data of the
// turn span, that of the own span, and last what has nothing to show.
func chooseSide(root, own found) found {
	f, rootLeft, ownLeft := root, root.after(), own
	if root.empty() || ownOrder[own.rank] < rootOrder[root.rank] {
		f, rootLeft, ownLeft = own, root, own.after()
		f.ofOwn = true
	}
	f.next = nil
	if !rootLeft.empty() || !ownLeft.empty() {
		next := chooseSide(rootLeft, ownLeft)
		f.next = &next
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
