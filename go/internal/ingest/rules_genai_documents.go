package ingest

import (
	"bytes"
	"encoding/json"
	"math/big"
	"strconv"
	"strings"
)

// The documents a retrieval returned, as the GenAI conventions write them: one attribute `gen_ai.retrieval.documents`
// that holds an array of objects (`id`, `score`, `content`, `metadata`), as an OTLP array of kvlists or as a string with
// a JSON array. The attribute is content and leaves the span; what the core needs from it is derived here, before, as
// one attribute per member and position, in the shape the compatibility table reads with a `{i}` source:
//
//	ctxflow_core.derived.gen_ai.retrieval.documents.{i}.id        the id, as text
//	ctxflow_core.derived.gen_ai.retrieval.documents.{i}.score     the score, as the producer sent it
//	ctxflow_core.derived.gen_ai.retrieval.documents.{i}.metadata  the allow-listed scalar members, as JSON text
//	ctxflow_core.hash.gen_ai.retrieval.documents.{i}.content      the plain text hash of the content
//
// A member that is missing or has another type gives no attribute, so that position has a gap.

const (
	genAIDocumentsKey    = "gen_ai.retrieval.documents"
	derivedDocumentsHead = "ctxflow_core.derived." + genAIDocumentsKey + "."
	derivedHashHead      = derivedHashPrefix + genAIDocumentsKey + "."
	// maxDerivedDocuments bounds the positions that get attributes: the same index bound as the projection.
	maxDerivedDocuments = 10_000
)

// derivedGenAIDocuments is the derived attributes of the `gen_ai.retrieval.documents` attributes of a span, and how many
// documents it left out. It gives at most attributesPerList attributes and documents below maxDerivedDocuments: the
// first documents that fit, each with all its attributes, so a document is never cut in the middle. Every document left
// out is counted in the tally (over_limit) and in the returned number, which the caller adds to the dropped attributes
// of the span, like the cap of the attributes a producer writes for the same documents.
func derivedGenAIDocuments(content []KeyValue, tally *Tally) (out []KeyValue, dropped int) {
	for _, a := range content {
		if normalizeKey(a.Key) != genAIDocumentsKey || a.Value == nil {
			continue
		}
		docs := genAIDocuments(a.Value)
		for i, doc := range docs {
			var attrs []KeyValue
			if i < maxDerivedDocuments {
				attrs = doc.attributes(strconv.Itoa(i))
			}
			if i >= maxDerivedDocuments || len(out)+len(attrs) > attributesPerList {
				dropped = len(docs) - i
				break
			}
			out = append(out, attrs...)
		}
		break
	}
	if dropped > 0 {
		tally.leave(causeDocuments, genAIDocumentsKey, int64(dropped))
	}
	return out, dropped
}

// genAIDocument is the members of one document that the core reads.
type genAIDocument struct {
	id       *AnyValue
	score    *AnyValue
	content  *string
	metadata []KeyValue
	// hasMetadata is true when the metadata member is an object.
	hasMetadata bool
}

func (d genAIDocument) attributes(at string) []KeyValue {
	var out []KeyValue
	if d.id != nil {
		if id, ok := scalarText(d.id); ok && id != "" && fitsText(id) {
			out = append(out, KeyValue{Key: derivedDocumentsHead + at + ".id", Value: &AnyValue{String: &id}})
		}
	}
	if d.score != nil && validScore(d.score) {
		out = append(out, KeyValue{Key: derivedDocumentsHead + at + ".score", Value: d.score})
	}
	if d.hasMetadata {
		if text, ok := filteredMembers(d.metadata); ok && fitsText(text) {
			out = append(out, KeyValue{Key: derivedDocumentsHead + at + ".metadata", Value: &AnyValue{String: &text}})
		}
	}
	if d.content != nil {
		if hash, ok := plainTextHash(*d.content); ok {
			out = append(out, KeyValue{Key: derivedHashHead + at + ".content", Value: &AnyValue{String: &hash}})
		}
	}
	return out
}

// validScore is a score the ledger accepts: a double, an int64 or a string within the text bound.
func validScore(v *AnyValue) bool {
	switch {
	case v.Double != nil:
		return true
	case v.Int != nil:
		return v.Int.IsInt64()
	case v.String != nil:
		return fitsText(*v.String)
	}
	return false
}

func fitsText(s string) bool { return fits(&AnyValue{String: &s}) }

// scalarText is the text of a string, integer, double or bool value.
func scalarText(v *AnyValue) (string, bool) {
	switch {
	case v.String != nil:
		return *v.String, true
	case v.Int != nil:
		return v.Int.String(), true
	case v.Double != nil:
		return numberText(*v.Double), true
	case v.Bool != nil:
		return strconv.FormatBool(*v.Bool), true
	}
	return "", false
}

// filteredMembers is the allow-listed scalar members of an object as JSON text (the rule of a `filter` value); false
// when none is left.
func filteredMembers(list []KeyValue) (string, bool) {
	var keys []string
	members := map[string]any{}
	for _, kv := range list {
		if kv.Value == nil || !filterKeyAllowed(kv.Key) {
			continue
		}
		var scalar any
		switch v := kv.Value; {
		case v.String != nil:
			scalar = *v.String
		case v.Bool != nil:
			scalar = *v.Bool
		case v.Double != nil:
			scalar = *v.Double
		case v.Int != nil:
			f, _ := new(big.Float).SetInt(v.Int).Float64()
			scalar = f
		default:
			continue
		}
		if _, seen := members[kv.Key]; !seen {
			keys = append(keys, kv.Key)
		}
		members[kv.Key] = scalar
	}
	if len(keys) == 0 {
		return "", false
	}
	return objectText(keys, members), true
}

// genAIDocuments are the documents the value holds, by position; a position that is not an object is an empty document.
func genAIDocuments(v *AnyValue) []genAIDocument {
	switch {
	case v.Array != nil:
		out := make([]genAIDocument, 0, len(v.Array.Values))
		for _, item := range v.Array.Values {
			if item == nil || item.KvList == nil {
				out = append(out, genAIDocument{})
				continue
			}
			out = append(out, documentFromKvList(item.KvList.Values))
		}
		return out
	case v.String != nil:
		return documentsFromJSON(*v.String)
	}
	return nil
}

func documentFromKvList(list []KeyValue) genAIDocument {
	var d genAIDocument
	for _, kv := range list {
		if kv.Value == nil {
			continue
		}
		switch kv.Key {
		case "id":
			d.id = kv.Value
		case "score":
			d.score = kv.Value
		case "content":
			d.content = kv.Value.String
		case "metadata":
			switch {
			case kv.Value.KvList != nil:
				d.metadata, d.hasMetadata = kv.Value.KvList.Values, true
			case kv.Value.String != nil:
				d.metadata, d.hasMetadata = membersOfJSON(*kv.Value.String)
			}
		}
	}
	return d
}

// membersOfJSON is the members of the JSON object a text holds, in order, with their scalar values.
func membersOfJSON(text string) ([]KeyValue, bool) {
	keys, members, ok := parseObjectOrdered(text)
	if !ok {
		return nil, false
	}
	out := make([]KeyValue, 0, len(keys))
	for _, k := range keys {
		if v := scalarValue(members[k]); v != nil {
			out = append(out, KeyValue{Key: k, Value: v})
		}
	}
	return out, true
}

func scalarValue(v any) *AnyValue {
	switch s := v.(type) {
	case string:
		return &AnyValue{String: &s}
	case bool:
		return &AnyValue{Bool: &s}
	case float64:
		return &AnyValue{Double: &s}
	}
	return nil
}

// documentsFromJSON is the documents of a string that holds a JSON array; none when it is not one.
func documentsFromJSON(text string) []genAIDocument {
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(text), &items); err != nil {
		return nil
	}
	out := make([]genAIDocument, 0, len(items))
	for _, raw := range items {
		var members map[string]json.RawMessage
		if err := json.Unmarshal(raw, &members); err != nil {
			out = append(out, genAIDocument{})
			continue
		}
		var d genAIDocument
		d.id = jsonScalar(members["id"])
		d.score = jsonScalar(members["score"])
		if c := jsonScalar(members["content"]); c != nil {
			d.content = c.String
		}
		if m, ok := members["metadata"]; ok {
			if bytes.HasPrefix(bytes.TrimSpace(m), []byte("{")) {
				d.metadata, d.hasMetadata = membersOfJSON(string(m))
			} else if s := jsonScalar(m); s != nil && s.String != nil {
				d.metadata, d.hasMetadata = membersOfJSON(*s.String)
			}
		}
		out = append(out, d)
	}
	return out
}

// jsonScalar is a JSON string, number or bool as a value; nil for anything else.
func jsonScalar(raw json.RawMessage) *AnyValue {
	if len(raw) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil
	}
	switch s := v.(type) {
	case string:
		return &AnyValue{String: &s}
	case bool:
		return &AnyValue{Bool: &s}
	case json.Number:
		if strings.ContainsAny(string(s), ".eE") {
			f, err := s.Float64()
			if err != nil {
				return nil
			}
			return &AnyValue{Double: &f}
		}
		if n, ok := new(big.Int).SetString(string(s), 10); ok {
			return &AnyValue{Int: n}
		}
	}
	return nil
}
