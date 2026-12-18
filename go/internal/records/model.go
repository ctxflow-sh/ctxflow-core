package records

import "github.com/ctxflow-sh/ctxflow-core/go/internal/trace"

// The read model of the record detail page: ids, versions, names, counts and times only, never content.

// Step is a step span next to a write: its declared name (or span name), outcome and received span.
type Step struct {
	Name    string         `json:"name"`
	Status  string         `json:"status" enum:"ok,failed"`
	Attempt *int32         `json:"attempt" nullable:"true"`
	Span    trace.SpanLink `json:"span"`
}

// WriteTurn is the turn a write ran in, and the tool call when the write was inside one.
type WriteTurn struct {
	Ref  string  `json:"ref"`
	Seq  *int32  `json:"seq" nullable:"true"`
	Tool *string `json:"tool" nullable:"true"`
}

// WriteOrigin is the request a write served, as safe facts: method, route template or path, status code, tool name.
type WriteOrigin struct {
	Protocol    string         `json:"protocol" enum:"http,mcp"`
	Method      string         `json:"method"`
	Target      *string        `json:"target" nullable:"true"`
	StatusCode  *int32         `json:"statusCode" nullable:"true"`
	Service     *string        `json:"service" nullable:"true"`
	Failed      bool           `json:"failed"`
	OutsideCall bool           `json:"outsideCall"`
	Span        trace.SpanLink `json:"span"`
}

// RecordWrite is one write of the record: a record source event.
type RecordWrite struct {
	Version    *string         `json:"version" nullable:"true"`
	WrittenAt  string          `json:"writtenAt"`
	Writer     string          `json:"writer"`
	Status     *string         `json:"status" nullable:"true" enum:"ok,failed"`
	Span       *trace.SpanLink `json:"span"`
	Turn       *WriteTurn      `json:"turn"`
	StepsAbove []Step          `json:"stepsAbove"`
	StepsBelow []Step          `json:"stepsBelow"`
	Origin     *WriteOrigin    `json:"origin"`
}

// RecordRead is one read of the record by a turn.
type RecordRead struct {
	TurnRef string  `json:"turnRef"`
	TurnSeq *int32  `json:"turnSeq" nullable:"true"`
	Tool    string  `json:"tool"`
	ReadAt  string  `json:"readAt"`
	Version *string `json:"version" nullable:"true"`
}

// Reads are the latest reads of a record and the count of all of them.
type Reads struct {
	Total int          `json:"total"`
	Items []RecordRead `json:"items"`
}

// RecordSummary is the facts of a record and its latest reads, computed on the first page of the writes only.
type RecordSummary struct {
	LatestVersion *string `json:"latestVersion" nullable:"true"`
	LastWrittenAt *string `json:"lastWrittenAt" nullable:"true"`
	LastReadAt    *string `json:"lastReadAt" nullable:"true"`
	WriteCount    int     `json:"writeCount"`
	Reads         Reads   `json:"reads"`
}

// Versions is a page of the writes of a record, newest first.
type Versions struct {
	Items      []RecordWrite `json:"items"`
	NextCursor *string       `json:"nextCursor" nullable:"true" minLength:"1"`
}

// Detail is one record: its writes and its reads.
type Detail struct {
	EnvironmentID string `json:"environmentId"`
	// SourceID is `<source>/<id>`.
	SourceID string `json:"sourceId"`
	Source   string `json:"source"`
	ID       string `json:"id"`
	// Summary is null on every page after the first.
	Summary  *RecordSummary `json:"summary"`
	Versions Versions       `json:"versions"`
}
