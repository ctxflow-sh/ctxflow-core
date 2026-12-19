//go:build upgrade

package upgrade

import (
	"encoding/json"
	"fmt"
)

// figures are the counts of one agent-traces fixture in expected.json.
type figures struct {
	Spans           int `json:"spans"`
	Turns           int `json:"turns"`
	ToolCalls       int `json:"tool_calls"`
	Conversations   int `json:"conversations"`
	RetrievedChunks int `json:"retrieved_chunks"`
	ToolCallsClient int `json:"tool_calls_client"`
	ToolCallsServer int `json:"tool_calls_server"`
}

// metricWant is the reference of a metric: a numerator and a denominator, or the reason it is unavailable (a substring).
type metricWant struct {
	Numerator   *int   `json:"numerator"`
	Denominator *int   `json:"denominator"`
	Unavailable string `json:"unavailable"`
}

// omissionWant is the reference of an omission kind: a count (a JSON number) or {"unavailable": reason substring}.
type omissionWant struct {
	Count       int
	Unavailable string
}

// UnmarshalJSON reads a number or an object with the reason.
func (w *omissionWant) UnmarshalJSON(data []byte) error {
	var reason struct {
		Unavailable string `json:"unavailable"`
	}
	if len(data) > 0 && data[0] == '{' {
		err := json.Unmarshal(data, &reason)
		w.Unavailable = reason.Unavailable
		return err
	}
	return json.Unmarshal(data, &w.Count)
}

// usageWant is the reference of the read API of one fixture: the metrics, the omissions per kind and the omissions per
// conversation key and kind.
type usageWant struct {
	Metrics        map[string]metricWant     `json:"metrics"`
	Omissions      map[string]omissionWant   `json:"omissions"`
	ByConversation map[string]map[string]int `json:"byConversation"`
}

// expectedFigures is tests/fixtures/agent-traces/expected.json: the figures of each fixture and its usage reference.
type expectedFigures struct {
	Fixtures map[string]figures
	Usage    map[string]usageWant
}

// UnmarshalJSON reads the figures under the name of each fixture and the usage reference under "usage" (which also holds notes).
func (e *expectedFigures) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	var usage map[string]json.RawMessage
	if err := json.Unmarshal(raw["usage"], &usage); err != nil {
		return fmt.Errorf("usage: %w", err)
	}
	e.Fixtures, e.Usage = map[string]figures{}, map[string]usageWant{}
	for _, name := range fixtures {
		var f figures
		if err := json.Unmarshal(raw[name], &f); err != nil {
			return fmt.Errorf("figures of %s: %w", name, err)
		}
		e.Fixtures[name] = f
		var w usageWant
		if err := json.Unmarshal(usage[name], &w); err != nil {
			return fmt.Errorf("usage of %s: %w", name, err)
		}
		e.Usage[name] = w
	}
	return nil
}
