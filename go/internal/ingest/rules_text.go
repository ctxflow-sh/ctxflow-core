package ingest

import (
	"strconv"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
)

// The text of a span as it is stored apart from the ledger: the content attributes that splitContent took off the
// span, its events and links, and the status message, each as one text with its size, stored whole. A message list or a
// long text is split (see splitDraft). Pure.

const (
	// OmittedTextKey is the key of the row that stands for texts left out of a span. Earlier versions wrote it when a
	// span or a request held more texts than they stored; the readers still read it.
	OmittedTextKey = "ctxflow.text.omitted"
	// StatusMessageKey is the key of the status message in the text store.
	StatusMessageKey = "status.message"
)

// Locations of a text in a span.
const (
	LocationSpan   = "span"
	LocationEvent  = "event"
	LocationLink   = "link"
	LocationStatus = "status"
)

// rawText is a text of a span before it is stored: one per content attribute, plus the status message.
type rawText struct {
	location  string
	position  int
	attribute KeyValue
}

// valueText is the text of a value: a string as it is, any other value as JSON (bytes as base64).
func valueText(v *AnyValue) string {
	if v != nil && v.String != nil {
		return *v.String
	}
	return jsonText(v)
}

// jsonText is JSON.stringify of anyValueToJson(v): objects list their keys the way JavaScript does.
func jsonText(v *AnyValue) string {
	switch {
	case v == nil:
		return "null"
	case v.String != nil:
		return jsQuote(*v.String)
	case v.Bool != nil:
		return strconv.FormatBool(*v.Bool)
	case v.Int != nil:
		if j, err := intToJSON(v.Int); err == nil {
			if f, ok := j.(float64); ok {
				return numberText(f)
			}
			return jsQuote(j.(string))
		}
		return jsQuote(v.Int.String())
	case v.Double != nil:
		return numberText(*v.Double)
	case v.Array != nil:
		parts := make([]string, len(v.Array.Values))
		for i, item := range v.Array.Values {
			parts[i] = jsonText(item)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case v.KvList != nil:
		return kvListText(v.KvList.Values)
	case v.Bytes != nil:
		return jsQuote(v.Bytes.Text)
	}
	return "null"
}

// kvListText is a key-value list as a JSON object: the last duplicate wins, and keys come in JavaScript order.
func kvListText(entries []KeyValue) string {
	var order []string
	values := make(map[string]*AnyValue, len(entries))
	for _, e := range entries {
		if _, seen := values[e.Key]; !seen {
			order = append(order, e.Key)
		}
		values[e.Key] = e.Value
	}
	parts := make([]string, 0, len(order))
	for _, k := range propertyOrder(order) {
		parts = append(parts, jsQuote(k)+":"+jsonText(values[k]))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// draftsOf is the texts of a span as they are stored, in the order of the span.
func draftsOf(texts []rawText) []spantext.Text {
	drafts := make([]spantext.Text, len(texts))
	for i, r := range texts {
		value := valueText(r.attribute.Value)
		drafts[i] = spantext.Text{Location: r.location, Position: r.position, Key: r.attribute.Key, Value: &value, Bytes: len(value)}
	}
	return drafts
}

// storableText refuses a text the database cannot store: a string with U+0000 or a lone surrogate.
func storableText(d spantext.Text) error {
	if err := assertString(d.Key); err != nil {
		return err
	}
	if d.Value != nil {
		return assertString(*d.Value)
	}
	return nil
}
