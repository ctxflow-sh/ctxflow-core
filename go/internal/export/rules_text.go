package export

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
)

// splitValue is what the contents of a split value say of it: their bytes, whether all of them are there, and whether the
// first one starts as a JSON object (see spantext.LayoutOf).
type splitValue struct {
	size          int64
	whole, object bool
}

// storedValue is a value of a page: its row and, when it is split, what its contents say.
type storedValue struct {
	head  TextAfterRow
	split splitValue
}

// wantsContents is whether the page needs the contents of the value: not for one that reads as expired.
func (v storedValue) wantsContents() bool {
	return v.head.Contents > 0 && !v.head.Expiring && v.head.ExpiredAt == nil && v.split.whole
}

// size is the text the value adds to its page.
func (v storedValue) size() int {
	switch {
	case v.wantsContents():
		layout := spantext.LayoutOf(v.head.Key, int(v.head.Contents), v.split.object, 0)
		return int(v.split.size) + layout.Overhead()
	case v.head.Value != nil && !v.head.Expiring:
		return len(*v.head.Value)
	}
	return 0
}

// textLine maps a row to its line. A value past the text retention reads as expired as of the read, before the sweep
// deletes it.
func textLine(r TextAfterRow) TextLine {
	line := TextLine{
		Type: "text", EnvironmentID: r.EnvironmentID, Seq: r.Seq, TraceID: r.TraceID, SpanID: r.SpanID, Location: r.Location,
		Position: r.Position, Key: r.Key, Value: r.Value, Bytes: r.Bytes, Truncated: r.Truncated,
		ReceivedAt: wire.ISO(r.ReceivedAt), ExpiredAt: wire.ISOPtr(r.ExpiredAt),
	}
	if r.Expiring {
		line.Value, line.ExpiredAt = nil, wire.ISOPtr(&r.ReadAt.Time)
	}
	return line
}

// line maps the value to its line; contents is those of each split value by row id. A split value that cannot be rebuilt
// reads as expired as of the read, as one past the text retention does.
func (v storedValue) line(contents map[int64][]string) TextLine {
	r := v.head
	line := textLine(r)
	if r.Contents == 0 || r.Expiring {
		return line
	}
	if v.wantsContents() {
		value := spantext.Join(r.Key, contents[r.ID])
		line.Value = &value
	} else if line.ExpiredAt == nil {
		line.ExpiredAt = wire.ISOPtr(&r.ReadAt.Time)
	}
	return line
}
