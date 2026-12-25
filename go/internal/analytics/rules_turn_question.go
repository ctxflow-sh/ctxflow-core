package analytics

import (
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The question of a turn: what the person wrote in the last message of theirs in the input. It is never an earlier one:
// when the input does not hold the latest, the question is not known. Pure.

// question is the text of a question, read out of the messages that hold it.
func (s shownTexts) question(f found) TextValue {
	if len(f.parts) > 0 {
		return s.assembledQuestion(f)
	}
	v := s.text(f)
	out := s.plain(f, messageValue.question, false)
	if !unknownValue(v) {
		return out
	}
	kept := 0
	if v.State == stateTruncated {
		kept = len(*v.Text)
	}
	return s.noQuestion(out, kept)
}

// unknownValue is whether a value holds input messages that do not give their question.
func unknownValue(v TextValue) bool {
	if v.Text == nil || v.Key == nil {
		return false
	}
	truncated := v.State == stateTruncated
	if _, quoted := quotedString(*v.Text, truncated); quoted {
		return false
	}
	read, ok := readMessageValue(*v.Key, *v.Text, truncated, v.event)
	return ok && read.asked().unknown
}

// noQuestion is a question that is not known: the text is empty and the input counts as not complete. kept is the size of
// the stored value when it was cut, else 0.
func (s shownTexts) noQuestion(v TextValue, kept int) TextValue {
	if v.State == "expired" || v.State == "not_shown" || (s.original && v.Text == nil) {
		return v
	}
	v.State = stateTruncated
	if s.original {
		// With nothing cut, the whole of what was received is kept.
		if kept == 0 && v.KeptBytes == nil {
			v.KeptBytes = v.Bytes
		}
		return v
	}
	empty := ""
	v.Text, v.cleaned, v.KeptBytes = &empty, true, nil
	if kept > 0 {
		size := wire.Int32(kept)
		v.KeptBytes = &size
	}
	return v
}

// assembledQuestion is the question of a text of many parts. Its state is that of the message that decides it: what was
// cut or lost of other messages does not make it incomplete.
func (s shownTexts) assembledQuestion(f found) TextValue {
	d := s.decide(f.parts)
	f.parts = d.parts
	v := s.plain(f, messageValue.question, false)
	switch {
	case d.unknown:
		kept := 0
		// The original view shows all the parts, so its sizes are theirs.
		if d.cut != nil && !s.original {
			kept, v.Bytes = len(s.values[d.cut.ID]), &d.cut.Bytes
		}
		return s.noQuestion(v, kept)
	// Parts that are not messages are shown as they are.
	case !d.said || v.Text == nil:
	case d.truncated || f.incomplete:
		v.State = stateTruncated
	case !s.original && *v.Text == "":
		v.State, v.KeptBytes = stateNoText, nil
	default:
		v.State, v.KeptBytes = "stored", nil
	}
	return v
}

// decision is what the parts of an assembled input say about its question.
type decision struct {
	// parts are those to read: all but those of other messages that have no value.
	parts []textPart
	// said is true when the parts are messages, unknown when they do not give the question, and truncated when the value of
	// the message that decides was not kept whole.
	said, unknown, truncated bool
	// cut is the row of the list of messages whose end was lost, when that is why the question is not known.
	cut *textRow
}

// decide looks for the message that decides the question, from the last one back.
func (s shownTexts) decide(parts []textPart) decision {
	groups := byMessage(parts)
	out := decision{}
	var later []message
	at := -1
	for i, group := range slices.Backward(groups) {
		messages, said := s.oneMessage(group)
		later = append(slices.Clone(messages), later...)
		out.said = out.said || said
		a := messageValue{messages: later}.asked()
		// A value of no known speaker that was not kept may be a later message of the person.
		lostUnnamed := areEvents(group) && s.speaker(group[0]) == "" && s.lacksValue(group)
		if !a.found && !lostUnnamed {
			continue
		}
		at, out.unknown = i, a.unknown
		out.truncated = slices.ContainsFunc(group, func(p textPart) bool { return p.row.Truncated })
		if a.message.lost {
			out.cut = group[0].row
		}
		break
	}
	for i, group := range groups {
		if i == at || !s.lacksValue(group) {
			out.parts = append(out.parts, group...)
		}
	}
	// With no value at all the parts say why.
	if len(out.parts) == 0 {
		out.parts = parts
	}
	return out
}

// lacksValue is whether a content of the message of these parts has no value.
func (s shownTexts) lacksValue(group []textPart) bool {
	return slices.ContainsFunc(group, func(p textPart) bool {
		_, ok := s.values[p.row.ID]
		return !p.bare && !ok
	})
}
