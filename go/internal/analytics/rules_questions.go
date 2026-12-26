package analytics

import (
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The question of a turn in a list: the prompt the turn page shows (see chooseSide), on one line and cut short. Pure.

const (
	// maxQuestionRunes is the length of a question in a list.
	maxQuestionRunes = 200
	// questionReadChars is the start of a plain value read for it: more than shown, as runs of spaces collapse.
	questionReadChars = 2 * maxQuestionRunes
	// questionTail is the messages read first from the end of an input, and questionTailGrowth how many times more are
	// read each time the message of the person is not among them.
	questionTail, questionTailGrowth = 4, 8
)

// listedText is the question of a turn as a list shows it: its start, or the reason it is not found.
type listedText struct {
	text, reason string
}

// listedQuestion is the question of one turn as far as its input was read.
type listedQuestion struct {
	turn      string
	root, own found
	// rootMore and ownMore are true when earlier messages were left out of the read of that span.
	rootMore, ownMore bool
}

// moreRows is whether a read of the rows of one span left out earlier messages.
func moreRows(rows []textRow) bool { return len(rows) > 0 && rows[0].More }

// inputs is the texts that can be the input of the turn, in order.
func (q listedQuestion) inputs() found { return chooseSide(q.root, q.own) }

// settled is the question of a turn, or ok false when more of its input has to be read: the message of the person is
// not among the messages read, or what was left out can change which text is the input.
func (q listedQuestion) settled(s shownTexts) (question listedText, found, ok bool) {
	f := s.asked(q.inputs())
	fromRoot := !f.ofOwn
	more := q.rootMore || q.ownMore
	if f.empty() {
		return listedText{}, false, !more
	}
	text := s.question(f)
	decided := f.rank == rankDocumented && !marked(f) && s.hasValue(f) && s.side(f, semconv.TextInput).question().decided
	if more && (!decided || (!fromRoot && q.rootMore)) {
		return listedText{}, false, false
	}
	switch {
	case f.row != nil && isMarker(f.row), text.Text == nil:
		return listedText{reason: text.Reason}, true, true
	}
	return listedText{text: *text.Text, reason: text.Reason}, true, true
}

// shortQuestion is text on one line, at most maxQuestionRunes long, with an ellipsis when it was cut.
func shortQuestion(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= maxQuestionRunes {
		return string(runes)
	}
	return string(runes[:maxQuestionRunes-1]) + "…"
}
