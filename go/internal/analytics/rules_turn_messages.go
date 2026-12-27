package analytics

import (
	"cmp"
	"slices"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The question, the answer and the thinking of a turn, from one list of messages and one rule each. The question is what
// the person wrote in the last message of theirs: it is never an earlier one, so when the input does not tell it, it is
// not found, with the reason. Pure.

const (
	stateNoText, stateTruncated, stateNotReceived, stateStored = "no_text", "truncated", "not_received", "stored"
	stateNotFound                                              = "not_found"
)

// The reasons a text is not found.
const (
	// reasonAnswered: a final reply follows the last message of the person.
	reasonAnswered = "answered"
	reasonNoPerson = "no_person"
	// reasonNoRole: no message of the person, and some that name no role.
	reasonNoRole = "no_role"
	// reasonCutAfter and reasonCutBefore: later messages, or the question itself, are lost with the end of the list.
	reasonCutAfter  = "cut_after"
	reasonCutBefore = "cut_before"
	// reasonToolCallsOnly: the model call of a step only asked for tools, so it wrote no answer.
	reasonToolCallsOnly = "tool_calls_only"
)

type sideKind int

const (
	sideInput sideKind = iota
	sideOutput
	// sideTranscript holds all the messages of a run, its replies too.
	sideTranscript
	// sideRaw is a value shown as it is stored.
	sideRaw
)

// side is the input or the output of a span, read: its messages, or its raw text. open is true when the source can go on
// past the last message.
type side struct {
	kind      sideKind
	msgs      []message
	open      bool
	text      string
	truncated bool
}

// reading is what a rule reads out of a side: a text with its state, a reason it is not found, or the row that says why
// it has no value. decided is true when the message of the person was found.
type reading struct {
	text, state, reason string
	lost                *textRow
	decided             bool
	// onlyCalls is true for an answer of a model that asked for tools and wrote nothing.
	onlyCalls bool
}

func textReading(text string, truncated bool) reading {
	state := stateStored
	switch {
	case truncated:
		state = stateTruncated
	case text == "":
		state = stateNoText
	}
	return reading{text: text, state: state, decided: true}
}

func notFound(reason string) reading { return reading{reason: reason} }

func (sd side) lostUnnamed(from int) bool {
	return slices.ContainsFunc(sd.msgs[from:], func(m message) bool { return m.state == msgLost && m.role == "" })
}

// lostSays is whether a message lost from a place on was left out by a row that states this fact.
func (sd side) lostSays(from int, mark string) bool {
	return slices.ContainsFunc(sd.msgs[from:], func(m message) bool {
		return m.state == msgLost && m.lostRow != nil && slices.Contains(m.lostRow.OmittedKeys, mark)
	})
}

// lastPerson is the place of the message that decides the question, or -1.
func (sd side) lastPerson() int {
	for i, m := range slices.Backward(sd.msgs) {
		if m.decides() {
			return i
		}
	}
	return -1
}

// question is the text written in the last message of the person.
func (sd side) question() reading {
	if sd.kind == sideRaw {
		return textReading(sd.text, sd.truncated)
	}
	at := sd.lastPerson()
	if at < 0 {
		return sd.noPerson()
	}
	asked := sd.msgs[at]
	text := strings.TrimSpace(strings.Join(asked.written(), "\n"))
	// What the ingest knew of the lost messages newer than the newest one of the person, when that is the one asked here.
	newest := !slices.ContainsFunc(sd.msgs[at+1:], message.isPerson)
	switch {
	case asked.state == msgLost:
		return reading{lost: asked.lostRow, decided: true}
	// A lost event is placed before the ones kept, wherever it was: the fact holds for the whole side.
	case sd.kind == sideInput && (answered(sd.msgs[at+1:]) || (newest && sd.lostSays(0, ingest.LaterAnsweredMark))):
		return reading{reason: reasonAnswered, decided: true}
	case sd.open || (sd.lostUnnamed(at+1) && (!newest || !sd.lostSays(at+1, ingest.LaterNotPersonMark))):
		return reading{reason: reasonCutAfter, decided: true}
	// A message that was cut before anything the person wrote: what they asked is in what was lost.
	case asked.state == msgCut && text == "":
		return reading{reason: reasonCutAfter, decided: true}
	}
	return textReading(text, asked.state == msgCut)
}

// noPerson is the question of a side with no message of the person.
func (sd side) noPerson() reading {
	switch {
	case sd.open || sd.lostUnnamed(0):
		return notFound(reasonCutBefore)
	case len(sd.msgs) == 0:
		return textReading("", false)
	case slices.ContainsFunc(sd.msgs, func(m message) bool { return m.role == "" }):
		return notFound(reasonNoRole)
	}
	return notFound(reasonNoPerson)
}

// answered is whether the messages hold a final reply of the model: one with a text that asks for no tool. A call is seen
// in the reply itself or, where the stored texts do not keep it, in what follows the reply.
func answered(messages []message) bool {
	for i, m := range messages {
		if m.fromModel() && !m.calls && len(m.text) > 0 && (i+1 == len(messages) || !messages[i+1].ofTool()) {
			return true
		}
	}
	return false
}

// replies is the messages of the model after the last message of the person.
func (sd side) replies() []message {
	var out []message
	for _, m := range sd.msgs[sd.lastPerson()+1:] {
		if m.fromModel() {
			out = append(out, m)
		}
	}
	return out
}

// answer is what the model wrote for the person, which can be nothing: its texts, or else the tools it calls.
func (sd side) answer() reading {
	if sd.kind == sideRaw {
		return textReading(sd.text, sd.truncated)
	}
	var texts, lines []string
	var lost *textRow
	cut, calls := sd.open, false
	for _, m := range sd.replies() {
		calls = calls || m.calls
		texts, lines = append(texts, m.text...), append(lines, m.callLines...)
		cut = cut || m.state != msgWhole
		if m.state == msgLost && lost == nil {
			lost = m.lostRow
		}
	}
	text := strings.TrimSpace(strings.Join(texts, "\n"))
	onlyCalls := text == "" && calls && lost == nil && !cut
	if text == "" {
		text = strings.Join(lines, "\n")
	}
	if text == "" && lost != nil {
		return reading{lost: lost}
	}
	out := textReading(text, cut)
	out.onlyCalls = onlyCalls
	return out
}

// speakerRole is the speaker of a part as a role.
func (s shownTexts) speakerRole(p textPart) string {
	return strings.ToLower(strings.TrimSpace(p.speakerName(s.values)))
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

// side reads the messages of a text of a role.
func (s shownTexts) side(f found, role semconv.TextRole) side {
	out := side{kind: sideInput}
	if role == semconv.TextOutput {
		out.kind = sideOutput
	}
	if len(f.parts) == 0 {
		s.wholeSide(f.row, role, &out)
	} else {
		for _, group := range byMessage(f.parts) {
			out.msgs = append(out.msgs, s.groupMessages(group, &out)...)
		}
	}
	// A message of an output that names no role is one of the model.
	if out.kind == sideOutput {
		for i := range out.msgs {
			if out.msgs[i].role == "" {
				out.msgs[i].role = "assistant"
			}
		}
	}
	return out
}

// wholeSide reads the value of one row.
func (s shownTexts) wholeSide(r *textRow, role semconv.TextRole, out *side) {
	value, ok := s.values[r.ID]
	if !ok {
		lost := message{}
		lost.lose(r)
		out.msgs = []message{lost}
		return
	}
	msgs, open, read := readValue(r.Key, value, r.Truncated, role)
	out.truncated = r.Truncated
	if !read {
		out.kind, out.text = sideRaw, unquoted(value, r.Truncated)
		return
	}
	if semconv.SourceOf(r.Key).Transcript {
		out.kind = sideTranscript
	}
	out.msgs, out.open = msgs, open
	stamp(out.msgs, r)
}

// stamp says which row the messages of a value were read from.
func stamp(msgs []message, r *textRow) {
	for i := range msgs {
		if r.Truncated {
			msgs[i].state = msgCut
		}
		thinking := msgs[i].thinking
		for j := range thinking {
			thinking[j].row = r
		}
	}
}

// groupMessages is the messages of the parts of one message. All of them are the speaker's; a part that names none (a
// list of messages of an event, or a choice) gives the messages it holds.
func (s shownTexts) groupMessages(group []textPart, out *side) []message {
	speaker := s.speakerRole(group[0])
	m := message{role: speaker}
	// An event with no speaker says itself who wrote what it holds.
	event := speaker == "" && group[0].row.Location == ingest.LocationEvent
	var loose []message
	for _, p := range group {
		read := s.readPart(p, speaker, out, &m)
		if event {
			loose = append(loose, read...)
			continue
		}
		for _, b := range read {
			m.merge(b)
		}
	}
	if event && group[0].kind == partContent && m.state != msgLost {
		return loose
	}
	return []message{m}
}

// readPart is the messages the value of a part holds; what the part says of its message without one goes to m.
func (s shownTexts) readPart(p textPart, speaker string, out *side, m *message) []message {
	value, ok := s.values[p.row.ID]
	switch {
	case ok && semconv.IsCallEventKey(semconv.TextOutput, p.row.Key):
		read := []message{callMessage(speaker, value)}
		stamp(read, p.row)
		return read
	// A list of calls left unread says no more than a call: its message made calls.
	case p.kind == partCall || (p.kind == partCallList && !ok):
		m.calls = true
	case p.kind == partBare:
	case p.kind == partOmitted || !ok:
		m.lose(p.row)
	case p.kind == partReasoning:
		var reasoned message
		reasoned.think(value)
		read := []message{reasoned}
		stamp(read, p.row)
		return read
	default:
		read := s.partMessages(p, value, speaker, out)
		stamp(read, p.row)
		if p.row.Truncated {
			m.state = max(m.state, msgCut)
		}
		return read
	}
	return nil
}

// callMessage is a reply that only asks for the tools of a chat `tool_calls` list.
func callMessage(speaker, value string) message {
	v, _ := decodeStructured(value)
	list, _ := v.([]any)
	return message{role: speaker, calls: true, callLines: chatCallLines(list)}
}

// partMessages reads the value of one part: the list of an attribute of messages that an event carries, or the content of
// one message.
func (s shownTexts) partMessages(p textPart, value, speaker string, out *side) []message {
	event := p.row.Location == ingest.LocationEvent
	if event && speaker == "" && semconv.SourceOf(p.row.Key).Vocabulary == semconv.VocabularyMessages {
		msgs, open, _ := readValue(p.row.Key, value, p.row.Truncated, semconv.TextInput)
		out.open = out.open || open
		return msgs
	}
	read := readContent(value, p.row.Truncated, event)
	// A history of messages kept as one content can lack the latest ones of the person, unless another speaker wrote it.
	out.open = out.open || (read.open && (speaker == "" || message{role: speaker}.isPerson()))
	// The prompt and the completion of an event with no speaker are the words of the person and of the model.
	if event && speaker == "" && read.plain && out.kind == sideInput {
		for i := range read.msgs {
			read.msgs[i].role = "user"
		}
	}
	return read.msgs
}

// keptSize is the size stored of the content of a text, when some of it was cut.
func keptSize(f found) *int32 {
	rows := []*textRow{f.row}
	if len(f.parts) > 0 {
		rows = nil
		for _, p := range contentParts(f.parts) {
			rows = append(rows, p.row)
		}
	}
	var size int
	cut := f.incomplete
	for _, r := range rows {
		size += int(r.Stored)
		cut = cut || r.Truncated
	}
	if !cut {
		return nil
	}
	kept := wire.Int32(size)
	return &kept
}

// base is what a text is before its value: its key, the size received and when.
func (f found) base() TextValue {
	if len(f.parts) == 0 {
		at := wire.ISO(f.row.ReceivedAt)
		return TextValue{Key: &f.row.Key, Bytes: &f.row.Bytes, ReceivedAt: &at}
	}
	return assembledBase(f.label, f.parts, contentParts(f.parts))
}

// hasValue is whether some value of the text was read.
func (s shownTexts) hasValue(f found) bool {
	return slices.ContainsFunc(f.rows(), func(r *textRow) bool {
		if r == nil {
			return false
		}
		_, ok := s.values[r.ID]
		return ok
	})
}

// marked is whether a text is nothing but a row that says why there is none.
func marked(f found) bool {
	return f.unread || f.silent || f.empty() || (f.row != nil && isMarker(f.row))
}

// settles is whether a text decides the question. One read as messages does not when none of them is of the person and
// nothing was cut away that could be one.
func (s shownTexts) settles(f found) bool {
	if marked(f) || !s.hasValue(f) {
		return true
	}
	sd := s.side(f, semconv.TextInput)
	return sd.kind == sideRaw || sd.lastPerson() >= 0 || sd.open || sd.lostUnnamed(0)
}

// asked is the text the question comes from: the first that settles it, else the first of all.
func (s shownTexts) asked(f found) found {
	for c := &f; c != nil; c = c.next {
		if s.settles(*c) {
			return *c
		}
	}
	return f
}

// question is the question of a text, and answer the answer of one.
func (s shownTexts) question(f found) TextValue { return s.shown(f, semconv.TextInput, side.question) }

func (s shownTexts) answer(f found) TextValue { return s.shown(f, semconv.TextOutput, side.answer) }

// shown is a text of a role as a rule reads it; in the original view it is as it is stored, unless it is not found.
func (s shownTexts) shown(f found, role semconv.TextRole, rule func(side) reading) TextValue {
	stored := s.text(f)
	if marked(f) || !s.hasValue(f) {
		return stored
	}
	r := rule(s.side(f, role))
	if r.onlyCalls && f.ofStepCall {
		r.reason = reasonToolCallsOnly
	}
	if r.reason != "" {
		return s.notFoundText(stored, f, r.reason)
	}
	out := f.base()
	if r.lost != nil {
		if s.original {
			return stored
		}
		out.State = textView(found{row: r.lost}, s.values, s.fetched).State
		return out
	}
	out.State, out.Text = r.state, &r.text
	out.cleaned = stored.Text == nil || *stored.Text != r.text
	// Both views of a value say the same size kept of it.
	kept := cmp.Or(keptSize(f), stored.KeptBytes)
	if kept == nil && len(f.parts) == 0 && out.State == stateTruncated {
		size := wire.Int32(int(f.row.Stored))
		kept = &size
	}
	if s.original {
		stored.KeptBytes = kept
		return stored
	}
	out.KeptBytes = kept
	return out
}

// onlyCalls is whether the output of a turn, read, is one of a model that only called tools.
func (s shownTexts) onlyCalls(f found) bool {
	return !marked(f) && s.hasValue(f) && s.side(f, semconv.TextOutput).answer().onlyCalls
}

// notFoundText is a question or an answer that is not found, with the reason: the text is empty, and in the original view the stored
// text stays. A text that expired or was left out keeps that state.
func (s shownTexts) notFoundText(v TextValue, f found, reason string) TextValue {
	if v.State == "expired" || v.State == "not_shown" || (s.original && v.Text == nil) {
		return v
	}
	// Both views of a value that was cut say the same size kept of it, whatever the rule finds in it.
	v.State, v.Reason, v.KeptBytes = stateNotFound, reason, cmp.Or(keptSize(f), v.KeptBytes)
	if !s.original {
		empty := ""
		v.Text, v.cleaned = &empty, true
	}
	return v
}
