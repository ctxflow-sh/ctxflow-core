package spantext

import "errors"

// Text is one text, ready to be stored. Value is nil when the span cap left no room for it.
type Text struct {
	Location string
	// Position is the index of the event or link; 0 for the span and the status.
	Position int
	Key      string
	Value    *string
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
}

// Rows are the rows of the texts of a batch, each with the seq its span got in the append.
func Rows(texts []SpanTexts, spanSeqs []int64) ([]Row, error) {
	var rows []Row
	for _, span := range texts {
		if span.Span >= len(spanSeqs) {
			return nil, ErrNoSeq
		}
		for _, t := range span.Texts {
			rows = append(rows, Row{
				Seq: spanSeqs[span.Span], TraceID: span.TraceID, SpanID: span.SpanID, StartedMS: span.StartedMS,
				Location: t.Location, Position: t.Position, Key: t.Key, Value: t.Value, Bytes: t.Bytes,
				Truncated: t.Truncated, OmittedKeys: t.OmittedKeys,
			})
		}
	}
	return rows, nil
}
