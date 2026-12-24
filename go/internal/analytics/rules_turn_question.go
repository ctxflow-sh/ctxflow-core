package analytics

import (
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The question of a turn: the message that decides it is the last of the input that is of the person, or that has no
// role. What comes after it does not change it, and what comes before it is history. Pure.

// question is the text of a question, read out of the messages that hold it. When the message that decides it has no
// role, no question was found: the text is empty, never an earlier one, and the input counts as not complete.
func (s shownTexts) question(f found) TextValue {
	if len(f.parts) > 0 {
		return s.assembledQuestion(f)
	}
	v := s.text(f)
	out := s.plain(f, messageValue.question, false)
	if s.unroledValue(v) {
		return s.noQuestion(out)
	}
	return out
}

// unroledValue is whether the message that decides the question in a value has no role.
func (s shownTexts) unroledValue(v TextValue) bool {
	if v.Text == nil || v.Key == nil {
		return false
	}
	truncated := v.State == stateTruncated
	if _, quoted := quotedString(*v.Text, truncated); quoted {
		return false
	}
	read, ok := readMessageValue(*v.Key, *v.Text, truncated, v.event)
	if !ok {
		return false
	}
	m, found := read.deciding()
	return found && m.unroled
}

// noQuestion is a question that was not found in what was kept of the input.
func (s shownTexts) noQuestion(v TextValue) TextValue {
	if v.State == "expired" || v.State == "not_shown" || (s.original && v.Text == nil) {
		return v
	}
	v.State = stateTruncated
	if !s.original {
		empty := ""
		v.Text, v.cleaned, v.KeptBytes = &empty, true, nil
	}
	return v
}

// assembledQuestion is the question of a text of many parts. Its state is that of the message that decides it: what was
// cut or lost of other messages does not make it incomplete.
func (s shownTexts) assembledQuestion(f found) TextValue {
	decision := s.decide(f.parts)
	if decision.parts != nil {
		f.parts = decision.parts
	}
	v := s.plain(f, messageValue.question, false)
	switch {
	case decision.unroled:
		return s.noQuestion(v)
	case decision.parts == nil || v.Text == nil:
	case decision.cut || f.incomplete:
		v.State = stateTruncated
	case !s.original && *v.Text == "":
		v.State = stateNoText
	default:
		v.State = "stored"
	}
	return v
}

// decision is what the parts of an assembled input say about its question.
type decision struct {
	// parts are those to read: all but the ones of other messages that have no value. nil when no message decides.
	parts []textPart
	// unroled is true when the message that decides has no role, and cut when its value was not kept whole.
	unroled, cut bool
}

// decide looks for the message that decides the question, from the last one back. A later message of someone else that
// has no value does not hide it.
func (s shownTexts) decide(parts []textPart) decision {
	groups := byMessage(parts)
	out := decision{}
	for at, group := range slices.Backward(groups) {
		decided, unroled := s.decidesIn(group)
		truncated := slices.ContainsFunc(group, func(p textPart) bool { return p.row.Truncated })
		// A cut value that names no speaker may have lost a later message.
		out.cut = out.cut || (truncated && (decided || s.speaker(group[0]) == ""))
		if !decided {
			continue
		}
		out.unroled = unroled
		for i, g := range groups {
			if i == at || !s.lacksValue(g) {
				out.parts = append(out.parts, g...)
			}
		}
		return out
	}
	return decision{}
}

// decidesIn is whether the message of these parts decides the question, and whether it does with no role. One of the
// person, or of nobody known, decides also when its value was not kept.
func (s shownTexts) decidesIn(group []textPart) (decides, unroled bool) {
	first, speaker := group[0], s.speaker(group[0])
	expired := first.speakerRow != nil && first.speakerRow.Expired
	if !areEvents(group) && speaker == "" && !expired && indexedOf(first.row.Key) == semconv.TextInput {
		return true, true
	}
	if s.lacksValue(group) {
		return speaker == "" || message{role: speaker}.isPerson(), false
	}
	messages, _ := s.oneMessage(group)
	m, found := messageValue{messages: messages}.deciding()
	return found, m.unroled
}

// lacksValue is whether a content of the message of these parts has no value.
func (s shownTexts) lacksValue(group []textPart) bool {
	return slices.ContainsFunc(group, func(p textPart) bool {
		_, ok := s.values[p.row.ID]
		return !p.bare && !ok
	})
}
