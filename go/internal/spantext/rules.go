package spantext

import (
	"errors"
	"maps"
	"slices"
)

// Text is one text, ready to be stored: inline in Value, or split in Contents. A row for texts left out has neither.
type Text struct {
	Location string
	// Position is the index of the event or link; 0 for the span and the status. On the row for texts left out it is one
	// more than the highest event index among the input messages of events left out, and 0 when there is none.
	Position int
	Key      string
	Value    *string
	// Contents is the value split, in order (see LayoutOf): each content is stored once per environment.
	Contents []Content
	// Bytes is the size of the whole value as received, in UTF-8 bytes.
	Bytes     int
	Truncated bool
	// OmittedKeys is, on the row that stands for the texts left out by the caps, the omitted keys a turn would show.
	OmittedKeys []string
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
	// ContentHashes are the hashes of the contents of a split value, in order; nil for an inline value.
	ContentHashes [][]byte `json:"content_hashes"`
}

// Content is a content of a split value: a row of span_text_content as the insert reads it. Hash is the sha256 of the
// canonical form of the text, which tells it apart in its environment.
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
			for _, content := range t.Contents {
				row.ContentHashes = append(row.ContentHashes, content.Hash)
				contents.add(content)
			}
			rows = append(rows, row)
		}
	}
	return rows, contents.inHashOrder(), nil
}

// contentSet is the contents of a batch by their hash.
type contentSet map[string]Content

// add keeps a content unless its hash is already there.
func (c contentSet) add(content Content) {
	if _, seen := c[string(content.Hash)]; !seen {
		c[string(content.Hash)] = content
	}
}

func (c contentSet) inHashOrder() []Content {
	out := make([]Content, 0, len(c))
	for _, hash := range slices.Sorted(maps.Keys(c)) {
		out = append(out, c[hash])
	}
	return out
}
