package ingest

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/evals"
)

// The body of POST /v1/scores: `{"scores":[...]}`. A body of another shape is refused whole; a bad entry only refuses
// itself. Pure.

// maxScoresPerRequest is the most scores of one request.
const maxScoresPerRequest = 100

// scoreJSON is one entry of the body.
type scoreJSON struct {
	TraceID string   `json:"traceId"`
	SpanID  string   `json:"spanId"`
	ItemRef string   `json:"itemRef"`
	Field   string   `json:"field"`
	Number  *float64 `json:"number"`
	Like    *bool    `json:"like"`
	Text    *string  `json:"text"`
	Comment string   `json:"comment"`
	Source  string   `json:"source"`
	Author  string   `json:"author"`
}

// scoreError is an entry that was not stored.
type scoreError struct {
	Index  int    `json:"index"`
	Reason string `json:"reason"`
}

// scoreRequest is a decoded body: the entries to write with their positions in it, and the ones already refused.
type scoreRequest struct {
	total   int
	entries []evals.Entry
	at      []int
	refused []scoreError
}

func decodeScoreRequest(body []byte) (scoreRequest, error) {
	var parsed struct {
		Scores []json.RawMessage `json:"scores"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return scoreRequest{}, reject(`the body must be a JSON object {"scores": [...]}`)
	}
	n := len(parsed.Scores)
	if n < 1 || n > maxScoresPerRequest {
		return scoreRequest{}, reject("scores must hold 1 to " + strconv.Itoa(maxScoresPerRequest) + " entries")
	}
	out := scoreRequest{total: n}
	for i, raw := range parsed.Scores {
		entry, problem := scoreEntry(raw)
		if problem != "" {
			out.refused = append(out.refused, scoreError{Index: i, Reason: problem})
			continue
		}
		out.entries = append(out.entries, entry)
		out.at = append(out.at, i)
	}
	return out, nil
}

// scoreEntry reads one entry, or says why it cannot be read. Unknown properties are ignored.
func scoreEntry(raw json.RawMessage) (evals.Entry, string) {
	var in *scoreJSON
	if err := json.Unmarshal(raw, &in); err != nil {
		if wrong, ok := errors.AsType[*json.UnmarshalTypeError](err); ok && wrong.Field != "" {
			return evals.Entry{}, wrong.Field + ": wrong type"
		}
		return evals.Entry{}, "expected an object"
	}
	if in == nil {
		return evals.Entry{}, "expected an object"
	}
	traceID, spanID := strings.ToLower(in.TraceID), strings.ToLower(in.SpanID)
	switch {
	case !validID(traceID, 16):
		return evals.Entry{}, "traceId: expected 32 hex characters, not all zeros"
	case spanID != "" && !validID(spanID, 8):
		return evals.Entry{}, "spanId: expected 16 hex characters, not all zeros"
	case strings.TrimSpace(in.Field) == "":
		return evals.Entry{}, "field: expected the name of a field"
	case in.Source != "" && in.Source != evals.SourceEndUser && in.Source != evals.SourceAPI:
		return evals.Entry{}, "source: expected end_user or api"
	}
	entry := evals.Entry{Source: in.Source, Author: in.Author}
	if entry.Source == "" {
		entry.Source = evals.SourceEndUser
	}
	entry.TraceID, entry.SpanID, entry.ItemRef, entry.Field = traceID, spanID, in.ItemRef, in.Field
	entry.Number, entry.Like, entry.Text, entry.Comment = in.Number, in.Like, in.Text, in.Comment
	return entry, ""
}
