package ingest

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
)

// The text of a span as it is stored apart from the ledger: the content attributes that splitContent took off the
// span, its events and links, and the status message, each as one text with its size, under the row caps below. A
// message list or a long text is split (see splitDraft). Pure.

const (
	// maxTextRowsPerSpan is the most texts per span (a split text counts once): past it, the remaining texts become one row with
	// OmittedTextKey (their total size, no value).
	maxTextRowsPerSpan = 256
	// maxTextRowsPerRequest is the most texts per request (all spans, markers apart): past it, every further span
	// with text gets only the OmittedTextKey row.
	maxTextRowsPerRequest = 10_000

	// OmittedTextKey is the key of the row that stands for the texts of a span left out by the row caps.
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

var itemTextKeyRe = regexp.MustCompile(`^(?:retrieval\.documents\.\d+\.document\.content|reranker\.output_documents\.\d+\.document\.content)$`)

func isItemTextKey(key string) bool { return itemTextKeyRe.MatchString(key) }

// rawText is a text before the caps: one per content attribute, plus the status message.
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

// textPriority orders what a turn shows first: inputs, outputs and the status message, then item texts, then the rest.
func textPriority(r rawText) int {
	switch {
	case r.location == LocationStatus:
		return 0
	case (r.location == LocationSpan || r.location == LocationEvent) && semconv.IsTurnTextKey(r.location == LocationEvent, r.attribute.Key):
		return 0
	case r.location != LocationSpan:
		return 2
	case isItemTextKey(r.attribute.Key):
		return 1
	}
	return 2
}

// draftTexts applies the row caps to the texts of one span: at most maxTextRowsPerSpan texts, and no more than *rows
// (what is left of the request's rows). The texts a turn shows come first; the rest is folded into one OmittedTextKey
// row with their total size and the keys among them that a turn shows. Every text that is kept is kept whole.
// What the caps leave out is counted in tally.
func draftTexts(raw []rawText, rows *int, tally *Tally) []spantext.Text {
	limit := max(0, min(maxTextRowsPerSpan, *rows))
	var ordered []rawText
	for p := range 3 {
		for _, r := range raw {
			if textPriority(r) == p {
				ordered = append(ordered, r)
			}
		}
	}
	keep := len(raw)
	if len(raw) > limit {
		keep = max(0, limit-1)
	}
	countOverRows(ordered[keep:], *rows, tally)
	*rows -= keep
	drafts := make([]spantext.Text, keep, keep+1)
	for i, r := range ordered[:keep] {
		drafts[i] = draftOf(r)
	}
	if keep < len(raw) {
		drafts = append(drafts, omittedRow(ordered[keep:]))
	}
	return drafts
}

// countOverRows counts the texts of a span that the row caps left out, with rows what is left of the request's: under
// the cap of a span, it is the cap of the request that left them out. A copy is not counted: its value stays on the span.
func countOverRows(rest []rawText, rows int, tally *Tally) {
	c := causeTextsPerSpan
	if rows < maxTextRowsPerSpan {
		c = causeTextsPerRequest
	}
	for _, r := range rest {
		if !isCopy(r) {
			tally.leave(c, "", 1)
		}
	}
}

// isCopy is whether a text copies an attribute that stays where it was: the role of an indexed message (roleCopies) or
// the type of a reasoning part (reasoningMarks).
func isCopy(r rawText) bool {
	k, ok := semconv.ParseIndexedMessageKey(r.attribute.Key)
	return ok && (k.Field == semconv.MessageRole || k.Field == semconv.MessagePartType)
}

func draftOf(r rawText) spantext.Text {
	value := valueText(r.attribute.Value)
	return spantext.Text{Location: r.location, Position: r.position, Key: r.attribute.Key, Value: &value, Bytes: len(value)}
}

func omittedRow(rest []rawText) spantext.Text {
	keys := []string{}
	total := 0
	for _, r := range rest {
		if textPriority(r) < 2 {
			keys = append(keys, r.attribute.Key)
		}
		total += len(valueText(r.attribute.Value))
	}
	return spantext.Text{Location: LocationSpan, Key: OmittedTextKey, Bytes: total, Truncated: true, OmittedKeys: keys}
}

// storableText refuses a text the database cannot store: a string with U+0000 or a lone surrogate.
func storableText(d spantext.Text) error {
	if err := assertString(d.Key); err != nil {
		return err
	}
	for _, k := range d.OmittedKeys {
		if err := assertString(k); err != nil {
			return err
		}
	}
	if d.Value != nil {
		return assertString(*d.Value)
	}
	return nil
}
