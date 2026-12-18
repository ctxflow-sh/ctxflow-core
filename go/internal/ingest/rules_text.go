package ingest

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
)

// The text of a span as it is stored apart from the ledger: the content attributes that splitContent took off the
// span, its events and links, and the status message, each as one text with its size, under the caps below. Pure.
// The reference is server/ingest/text.ts and server/text/roles.ts.

const (
	// maxTextBytesPerAttribute is the most UTF-8 bytes kept of one attribute value; the rest is cut (truncated).
	maxTextBytesPerAttribute = 64 * 1024
	// maxTextBytesPerSpan is the most UTF-8 bytes kept per span (all its texts). Past it, a text is not kept: its row
	// says so (truncated, no value).
	maxTextBytesPerSpan = 512 * 1024
	// maxTextRowsPerSpan is the most text rows per span: past it, the remaining texts become one row with
	// OmittedTextKey (their total size, no value).
	maxTextRowsPerSpan = 256
	// maxTextRowsPerRequest is the most text rows per request (all spans, markers apart): past it, every further span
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

// inputKeys and outputKeys are the keys that hold the input and the output of a span, first match wins.
var (
	inputKeys  = []string{"input.value", "gen_ai.input.messages", "gen_ai.tool.call.arguments", "traceloop.entity.input", "gen_ai.prompt"}
	outputKeys = []string{"output.value", "gen_ai.output.messages", "gen_ai.tool.call.result", "traceloop.entity.output", "gen_ai.completion"}
)

var itemTextKeyRe = regexp.MustCompile(`^(?:retrieval\.documents\.\d+\.document\.content|reranker\.output_documents\.\d+\.document\.content)$`)

func isInputOutputKey(key string) bool {
	return slices.Contains(inputKeys, key) || slices.Contains(outputKeys, key)
}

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
	var indexed, named []string
	for _, k := range order {
		if _, isIndex := arrayIndex(k); isIndex {
			indexed = append(indexed, k)
		} else {
			named = append(named, k)
		}
	}
	slices.SortFunc(indexed, func(a, b string) int {
		x, _ := arrayIndex(a)
		y, _ := arrayIndex(b)
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	})
	parts := make([]string, 0, len(order))
	for _, k := range append(indexed, named...) {
		parts = append(parts, jsQuote(k)+":"+jsonText(values[k]))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// cutUTF8 is the first max UTF-8 bytes of text, cut at a code point boundary.
func cutUTF8(text string, max int) string {
	if len(text) <= max {
		return text
	}
	end := max
	// Back off continuation bytes (10xxxxxx) so the cut never splits a code point.
	for end > 0 && text[end]&0xc0 == 0x80 {
		end--
	}
	return text[:end]
}

// textPriority orders what a turn shows first: inputs, outputs and the status message, then item texts, then the rest.
func textPriority(r rawText) int {
	switch {
	case r.location == LocationStatus:
		return 0
	case r.location != LocationSpan:
		return 2
	case isInputOutputKey(r.attribute.Key):
		return 0
	case isItemTextKey(r.attribute.Key):
		return 1
	}
	return 2
}

// draftTexts applies the caps to the texts of one span, in order: each value is cut to maxTextBytesPerAttribute; once
// maxTextBytesPerSpan is spent, later values are not kept (their row keeps the key and size). At most
// maxTextRowsPerSpan rows, and no more than *rows (what is left of the request's rows): the rest is folded into one
// OmittedTextKey row with their total size and the keys among them that a turn shows.
func draftTexts(raw []rawText, rows *int) []spantext.Text {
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
	*rows -= keep
	room := maxTextBytesPerSpan
	drafts := make([]spantext.Text, 0, keep+1)
	for _, r := range ordered[:keep] {
		drafts = append(drafts, draftOf(r, &room))
	}
	if keep < len(raw) {
		drafts = append(drafts, omittedRow(ordered[keep:]))
	}
	return drafts
}

func draftOf(r rawText, room *int) spantext.Text {
	full := valueText(r.attribute.Value)
	size := len(full)
	capBytes := min(maxTextBytesPerAttribute, *room)
	var value *string
	switch {
	case size == 0:
		empty := ""
		value = &empty
	case capBytes > 0:
		cut := cutUTF8(full, capBytes)
		value = &cut
	}
	kept := 0
	if value != nil {
		kept = len(*value)
	}
	*room -= kept
	return spantext.Text{Location: r.location, Position: r.position, Key: r.attribute.Key, Value: value, Bytes: size, Truncated: kept < size}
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
