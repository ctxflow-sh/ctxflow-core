package export

import (
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
)

// splitValue is what the parts of a split value say of it: the rows that hold it, in part order, its size, when a part
// of it expired (nil when none did) and whether all its parts are there.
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

// splitValues is the split values among the parts read, by the id of their first part.
func splitValues(parts []TextPartsRow) map[int64]splitValue {
	places := spantext.ValueRows(parts)
	out := make(map[int64]splitValue, len(places))
	for _, mine := range places {
		value := splitValue{whole: parts[mine[len(mine)-1]].Last}
		for n, at := range mine {
			p := parts[at]
			value.ids = append(value.ids, p.ID)
			value.bytes += p.Bytes
			value.whole = value.whole && p.Part != nil && int(*p.Part) == n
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
// expired as of the read, before the sweep removes it, and so does a split value with a part or a content gone: never a
// value with a hole.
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
	var value strings.Builder
	for _, id := range v.pieceIDs() {
		piece, found := pieces[id]
		if !found {
			value.Reset()
			break
		}
		value.WriteString(piece)
	}
	switch {
	case value.Len() > 0:
		text := value.String()
		line.Value = &text
	case line.ExpiredAt == nil:
		line.ExpiredAt = wire.ISOPtr(&r.ReadAt.Time)
	}
	return line
}
