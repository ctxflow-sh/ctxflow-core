package export

import (
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
)

// splitValue is what the parts of a split value say of it: the rows that hold it, in part order, the size of those
// rows, when a part of it expired (nil when none did) and whether it can be rebuilt: all its parts and contents are there.
type splitValue struct {
	ids       []int64
	bytes     int32
	expiredAt *time.Time
	whole     bool
}

// ValueKey says which value the part is of, and which part of it.
func (p TextPartsRow) ValueKey() (spantext.ValueKey, *int32) {
	return spantext.ValueKey{Seq: p.Seq, Location: p.Location, Key: p.Key, Position: p.Position}, p.Part
}

// ClosesValue is whether the part is the last of its value.
func (p TextPartsRow) ClosesValue() bool { return p.Closes }

// EarlierLeftOut is false: the export reads every part.
func (p TextPartsRow) EarlierLeftOut() bool { return false }

// splitValues is the split values among the parts read, by the id of their first part.
func splitValues(parts []TextPartsRow) map[int64]splitValue {
	stored := spantext.Values(parts)
	out := make(map[int64]splitValue, len(stored))
	for _, mine := range stored {
		value := splitValue{whole: mine.Whole}
		for _, at := range mine.Rows {
			p := parts[at]
			value.ids = append(value.ids, p.ID)
			value.bytes += p.Bytes
			value.whole = value.whole && !p.Gone
			if value.expiredAt == nil {
				value.expiredAt = p.ExpiredAt
			}
		}
		out[value.ids[0]] = value
	}
	return out
}

// storedValue is a value of a page: its head row and, when it is split, what its parts say.
type storedValue struct {
	head  TextAfterRow
	split splitValue
}

// pieceIDs are the parts whose content the page needs: none for a value that reads as expired.
func (v storedValue) pieceIDs() []int64 {
	if v.head.Part == nil || v.head.Expiring || v.split.expiredAt != nil || !v.split.whole {
		return nil
	}
	return v.split.ids
}

// size is the text the value adds to its page.
func (v storedValue) size() int {
	switch {
	case v.pieceIDs() != nil:
		return int(v.split.bytes)
	case v.head.Value != nil && !v.head.Expiring:
		return len(*v.head.Value)
	}
	return 0
}

// textLine maps a head row to its line. A value past the text retention reads as expired as of the read, before
// the sweep deletes it.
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

// line maps the value to its line; pieces is the bytes of each part by row id. A value past the text retention reads as
// expired as of the read, before the sweep removes it, and so does a split value that cannot be rebuilt. The size of a
// split value is that of the rows it has: the size received is kept nowhere else, so it is short when rows are gone.
func (v storedValue) line(pieces map[int64]string) TextLine {
	r := v.head
	line := textLine(r)
	if r.Part == nil {
		return line
	}
	line.Bytes = v.split.bytes
	if r.Expiring {
		return line
	}
	line.ExpiredAt = wire.ISOPtr(v.split.expiredAt)
	if ids := v.pieceIDs(); ids != nil {
		var value strings.Builder
		for _, id := range ids {
			value.WriteString(pieces[id])
		}
		text := value.String()
		line.Value = &text
	} else if line.ExpiredAt == nil {
		line.ExpiredAt = wire.ISOPtr(&r.ReadAt.Time)
	}
	return line
}
