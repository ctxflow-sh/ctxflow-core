package harness

import (
	"cmp"
	"fmt"
)

// Selection is what a selection step (a reranker or a step of the user) declares, in the native ctxflow keys. A nil list is
// left out of the span; an empty, non-nil one is written empty.
type Selection struct {
	// Kind is ctxflow.tool.kind: rerank or select.
	Kind string
	// Input are the ids the step received, InputScores their scores and InputMetadata the metadata JSON of each.
	Input         []string
	InputScores   []float64
	InputHashes   []string
	InputMetadata []string
	// Kept are the ids the step passed on, KeptHashes and KeptScores their hashes and scores.
	Kept       []string
	KeptHashes []string
	KeptScores []float64
	// Status is ctxflow.tool.status; default OK.
	Status string
	// Name, Reason and Source are ctxflow.selection.name, ctxflow.selection.reason and ctxflow.data.source.
	Name, Reason, Source string
}

func (s Selection) attributes() []KeyValue {
	attrs := []KeyValue{Attribute("ctxflow.tool.name", s.Kind), Attribute("ctxflow.tool.kind", s.Kind)}
	for _, list := range []struct {
		key    string
		values []string
	}{
		{"ctxflow.selection.input_ids", s.Input},
		{"ctxflow.selection.input_hashes", s.InputHashes},
		{"ctxflow.selection.input_metadata", s.InputMetadata},
		{"ctxflow.retrieval.item_ids", s.Kept},
		{"ctxflow.retrieval.item_hashes", s.KeptHashes},
	} {
		if list.values != nil {
			attrs = append(attrs, StringList(list.key, list.values))
		}
	}
	if s.InputScores != nil {
		attrs = append(attrs, DoubleList("ctxflow.selection.input_scores", s.InputScores))
	}
	if s.KeptScores != nil {
		attrs = append(attrs, DoubleList("ctxflow.retrieval.item_scores", s.KeptScores))
	}
	for _, kv := range [][2]string{
		{"ctxflow.selection.name", s.Name},
		{"ctxflow.selection.reason", s.Reason},
		{"ctxflow.data.source", s.Source},
		{"ctxflow.tool.status", cmp.Or(s.Status, "OK")},
	} {
		if kv[1] != "" {
			attrs = append(attrs, Attribute(kv[0], kv[1]))
		}
	}
	return attrs
}

// SelectionSpan is the span of a selection step: `retrieval.select` for a select, a tool call of an agent for a reranker.
func SelectionSpan(o SpanOptions, s Selection) OTLPSpan {
	name := "agent.tool_call"
	if s.Kind == "select" {
		name = "retrieval.select"
	}
	return NewSpan(withAttributes(o, name, s.attributes()...))
}

// RerankedDocument is a document of an OpenInference reranker; an empty ID or Metadata is left out, and an empty Text is
// written as "text of <ID>".
type RerankedDocument struct {
	ID, Text string
	Score    float64
	Metadata string
}

// RerankerSpan is an OpenInference RERANKER span with the documents it received and the ones it passed on. Its model name
// is "unknown", as LlamaIndex writes it for a model that has none: it never names the step.
func RerankerSpan(o SpanOptions, name string, input, output []RerankedDocument) OTLPSpan {
	attrs := []KeyValue{Attribute("openinference.span.kind", "RERANKER"), Attribute("reranker.model_name", "unknown")}
	for side, documents := range map[string][]RerankedDocument{"input": input, "output": output} {
		for i, d := range documents {
			key := fmt.Sprintf("reranker.%s_documents.%d.document.", side, i)
			attrs = append(attrs, Attribute(key+"content", cmp.Or(d.Text, "text of "+d.ID)), Attribute(key+"score", d.Score))
			if d.ID != "" {
				attrs = append(attrs, Attribute(key+"id", d.ID))
			}
			if d.Metadata != "" {
				attrs = append(attrs, Attribute(key+"metadata", d.Metadata))
			}
		}
	}
	return NewSpan(withAttributes(o, name, attrs...))
}
