package spantext

import (
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The one place that says how the contents of a split value make it, for the write and for every reader. A list of
// messages has one content per message. The object that wraps such a list (see semconv.MessageList) adds one for its
// bytes before the first message and one for those after the last. Any other text is one content, the whole of it. Pure.

// Layout says what a value takes of its contents, numbered from 1: those from From on, a comma before each of those
// numbered CommaFrom to CommaTo, and Open and Close around them all.
type Layout struct {
	From, CommaFrom, CommaTo int
	Open, Close              string
	// Elements is the messages of the list the value holds; 0 when it is not split by message.
	Elements int
}

// LayoutOf is the layout of the value of key split in contents contents; object is whether the first one starts as a
// JSON object, which tells a list of one message from one whole text. With last above 0, only the last messages of a
// list are taken, closed as a list again.
func LayoutOf(key string, contents int, object bool, last int) Layout {
	member, list := semconv.MessageList(key)
	switch {
	case list && member != "" && contents > 2:
		out := Layout{From: 1, CommaFrom: 3, CommaTo: contents - 1, Elements: contents - 2}
		if last > 0 && last < out.Elements {
			out.From, out.CommaFrom, out.Open = contents-last, contents-last+1, "["
		}
		return out
	case list && member == "" && (contents > 1 || object):
		out := Layout{From: 1, CommaFrom: 2, CommaTo: contents, Open: "[", Close: "]", Elements: contents}
		if last > 0 && last < out.Elements {
			out.From, out.CommaFrom = contents-last+1, contents-last+2
		}
		return out
	}
	return Layout{From: 1, CommaFrom: 2, CommaTo: 1}
}

// Overhead is the bytes the value holds besides its contents.
func (l Layout) Overhead() int {
	return len(l.Open) + len(l.Close) + max(0, l.CommaTo-l.CommaFrom+1)
}

// Join is the whole value of key made of its contents, which are all of them, in order.
func Join(key string, contents []string) string {
	layout := LayoutOf(key, len(contents), len(contents) > 0 && strings.HasPrefix(contents[0], "{"), 0)
	var out strings.Builder
	out.WriteString(layout.Open)
	for i, content := range contents {
		if n := i + 1; n >= layout.CommaFrom && n <= layout.CommaTo {
			out.WriteByte(',')
		}
		out.WriteString(content)
	}
	out.WriteString(layout.Close)
	return out.String()
}
