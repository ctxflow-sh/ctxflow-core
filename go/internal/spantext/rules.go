package spantext

import (
	"errors"
	"maps"
	"slices"
)

// Text is one text, ready to be stored: inline in Value, or split in Parts. A row for texts left out has neither.
type Text struct {
	Location string
	// Position is the index of the event or link; 0 for the span and the status.
	Position int
	Key      string
	Value    *string
	// Parts is the value split: each part's content is stored once per environment.
	Parts []Part
	// Bytes is the size of the whole value as received, in UTF-8 bytes.
	Bytes     int
	Truncated bool
	// OmittedKeys is, on the row that stands for the texts left out by the caps, the omitted keys a turn would show.
	OmittedKeys []string
}

// Part is one part of a split text.
type Part struct {
	// Lead is the bytes of the value before this part's content, and Tail, on the last part only, those after it.
	Lead string
	Tail *string
	// Value is the content and Hash the sha256 of its canonical form, which tells it apart in its environment.
	Value string
	Hash  []byte
}

// SpanTexts is the texts of one span of a batch (Span is its index in the batch).
type SpanTexts struct {
	Span    int
	TraceID string
	SpanID  string
	// StartedMS is the start of the span in milliseconds since the epoch; 0 when it did not say.
	StartedMS int64
	Texts     []Text
}

// ErrNoSeq means a text names a span the append gave no seq.
var ErrNoSeq = errors.New("text: span without a seq")

// Row is a row of span_text as the insert reads it.
type Row struct {
	Seq         int64    `json:"seq"`
	TraceID     string   `json:"trace_id"`
	SpanID      string   `json:"span_id"`
	StartedMS   int64    `json:"started_ms"`
	Location    string   `json:"location"`
	Position    int      `json:"position"`
	Key         string   `json:"key"`
	Value       *string  `json:"value"`
	Bytes       int      `json:"bytes"`
	Truncated   bool     `json:"truncated"`
	OmittedKeys []string `json:"omitted_keys"`
	// Part is the place of a part of a split value, with the hash of its content; both are nil for an inline value.
	Part        *int    `json:"part"`
	ContentHash []byte  `json:"content_hash"`
	PartLead    *string `json:"part_lead"`
	PartTail    *string `json:"part_tail"`
}

// Content is a row of span_text_content as the insert reads it.
type Content struct {
	Hash  []byte `json:"hash"`
	Value string `json:"value"`
	Bytes int    `json:"bytes"`
}

// Rows are the rows of the texts of a batch, each with the seq its span got in the append, and the contents of the
// split values, each once (the first that came) and in hash order.
func Rows(texts []SpanTexts, spanSeqs []int64) ([]Row, []Content, error) {
	var rows []Row
	contents := contentSet{}
	for _, span := range texts {
		if span.Span >= len(spanSeqs) {
			return nil, nil, ErrNoSeq
		}
		for _, t := range span.Texts {
			row := Row{
				Seq: spanSeqs[span.Span], TraceID: span.TraceID, SpanID: span.SpanID, StartedMS: span.StartedMS,
				Location: t.Location, Position: t.Position, Key: t.Key, Value: t.Value, Bytes: t.Bytes,
				Truncated: t.Truncated, OmittedKeys: t.OmittedKeys,
			}
			if len(t.Parts) == 0 {
				rows = append(rows, row)
				continue
			}
			for i, part := range t.Parts {
				rows = append(rows, partRow(row, i, part))
				contents.add(part)
			}
		}
	}
	return rows, contents.inHashOrder(), nil
}

// contentSet is the contents of a batch by their hash.
type contentSet map[string]Content

// add keeps the content of a part unless its hash is already there.
func (c contentSet) add(part Part) {
	if _, seen := c[string(part.Hash)]; !seen {
		c[string(part.Hash)] = Content{Hash: part.Hash, Value: part.Value, Bytes: len(part.Value)}
	}
}

func (c contentSet) inHashOrder() []Content {
	out := make([]Content, 0, len(c))
	for _, hash := range slices.Sorted(maps.Keys(c)) {
		out = append(out, c[hash])
	}
	return out
}

// partRow is the row of one part of the value row stands for: no value of its own, and the size of the bytes of the
// value it covers.
func partRow(row Row, index int, part Part) Row {
	lead, size := part.Lead, len(part.Lead)+len(part.Value)
	if part.Tail != nil {
		size += len(*part.Tail)
	}
	row.Value, row.Bytes, row.Part, row.ContentHash, row.PartLead, row.PartTail = nil, size, &index, part.Hash, &lead, part.Tail
	return row
}
