package ingest

import (
	"cmp"
	"regexp"
	"slices"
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
	// maxTextRowsPerRequest is the most texts per request (all spans, markers apart): past it, the texts left, those a
	// turn shows last of all, are left out.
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

// The classes of texts under the row caps, the first kept first: what a turn shows, then item texts, then the rest.
const (
	priorityTurn = iota
	priorityItem
	priorityRest
	priorities // the number of classes
)

func textPriority(r rawText) int {
	switch {
	case r.location == LocationStatus:
		return priorityTurn
	case (r.location == LocationSpan || r.location == LocationEvent) && semconv.IsTurnTextKey(r.location == LocationEvent, r.attribute.Key):
		return priorityTurn
	case r.location == LocationSpan && isItemTextKey(r.attribute.Key):
		return priorityItem
	}
	return priorityRest
}

// The order of the texts a turn shows within one span: the status message and the outputs, then whole inputs, then the
// input messages, the newest first.
const (
	groupOutput = iota
	groupInput
	groupInputMessage
)

// rankedText is a text of a span with its place in the order the caps keep texts in.
type rankedText struct {
	// at is the place of the text in the span, and field the order of the fields of one indexed message.
	at, priority, group, age, field int
}

func rankText(at int, r rawText) rankedText {
	out := rankedText{at: at, priority: textPriority(r), group: groupOutput}
	if out.priority != priorityTurn || r.location == LocationStatus {
		return out
	}
	key := r.attribute.Key
	if k, ok := semconv.ParseIndexedMessageKey(key); ok {
		if k.Role == semconv.TextInput {
			out.group, out.age = groupInputMessage, -k.Index
			// A message cut by a cap keeps who wrote it, and a part of reasoning is never kept without its mark.
			switch k.Field {
			case semconv.MessagePartType:
			case semconv.MessageRole:
				out.field = 1
			default:
				out.field = 2
			}
		}
		return out
	}
	event := r.location == LocationEvent
	switch {
	case event && semconv.IsEventTextKey(semconv.TextOutput, key):
	case !event && slices.Contains(semconv.TextKeys(semconv.TextOutput), semconv.NormalizeKey(key)):
	case event && !semconv.IsTextKey(key):
		// The event of one message: a later event is a newer message.
		out.group, out.age = groupInputMessage, -r.position
	default:
		out.group = groupInput
	}
	return out
}

// spanCap is the texts of one span under the row caps: all of them in the order the caps keep them, and how many are.
type spanCap struct {
	texts  []rawText
	ranked []rankedText
	kept   int
	// most is what the cap of a span lets it keep: one row less than the cap when some are left out, for the marker.
	most int
}

func newSpanCap(texts []rawText) spanCap {
	out := spanCap{texts: texts, ranked: make([]rankedText, len(texts)), most: len(texts)}
	for i, r := range texts {
		out.ranked[i] = rankText(i, r)
	}
	slices.SortStableFunc(out.ranked, func(a, b rankedText) int {
		return cmp.Or(cmp.Compare(a.priority, b.priority), cmp.Compare(a.group, b.group), cmp.Compare(a.age, b.age),
			cmp.Compare(a.field, b.field))
	})
	if len(texts) > maxTextRowsPerSpan {
		out.most = maxTextRowsPerSpan - 1
	}
	return out
}

// capTexts applies the row caps to the texts of the spans of one request: at most maxTextRowsPerSpan texts per span and
// maxTextRowsPerRequest per request. The request's rows go first to the texts a turn shows of every span, then to the
// item texts, then to the rest. The texts of a span that are left out are folded into one OmittedTextKey row with their
// total size and the keys among them that a turn shows. Every text that is kept is kept whole. What the caps leave out
// is counted in tally.
func capTexts(spans [][]rawText, tally *Tally) [][]spantext.Text {
	caps := make([]spanCap, len(spans))
	for i, texts := range spans {
		caps[i] = newSpanCap(texts)
	}
	rows := maxTextRowsPerRequest
	for priority := range priorities {
		for i := range caps {
			c := &caps[i]
			for c.kept < c.most && rows > 0 && c.ranked[c.kept].priority == priority {
				c.kept++
				rows--
			}
		}
	}
	out := make([][]spantext.Text, len(caps))
	for i, c := range caps {
		out[i] = c.drafts(tally)
	}
	return out
}

// drafts is the texts of a span that are kept, by class and in the order of the span, and the row of those left out.
func (c spanCap) drafts(tally *Tally) []spantext.Text {
	kept := make([]bool, len(c.texts))
	for i, r := range c.ranked {
		switch {
		case i < c.kept:
			kept[r.at] = true
		case i < c.most:
			countLeftOut(c.texts[r.at], causeTextsPerRequest, tally)
		default:
			countLeftOut(c.texts[r.at], causeTextsPerSpan, tally)
		}
	}
	drafts := make([]spantext.Text, 0, c.kept+1)
	var rest []rawText
	for priority := range priorities {
		for i, r := range c.texts {
			switch {
			case textPriority(r) != priority:
			case kept[i]:
				drafts = append(drafts, draftOf(r))
			default:
				rest = append(rest, r)
			}
		}
	}
	if len(rest) > 0 {
		drafts = append(drafts, omittedRow(rest))
	}
	return drafts
}

// countLeftOut counts a text that a row cap left out. A copy is not counted: its value stays on the span.
func countLeftOut(r rawText, c cause, tally *Tally) {
	if !isCopy(r) {
		tally.leave(c, "", 1)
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

// omittedRow stands for the texts left out. Its position is one more than the highest event index among the input
// messages kept as events that are left out, so that a reader places them before the ones kept; 0 when there is none.
func omittedRow(rest []rawText) spantext.Text {
	keys := []string{}
	total, position := 0, 0
	for _, r := range rest {
		if r.location == LocationEvent && rankText(0, r).group == groupInputMessage {
			position = max(position, r.position+1)
		}
		if textPriority(r) != priorityRest {
			keys = append(keys, r.attribute.Key)
		}
		total += len(valueText(r.attribute.Value))
	}
	return spantext.Text{Location: LocationSpan, Position: position, Key: OmittedTextKey, Bytes: total, Truncated: true, OmittedKeys: keys}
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
