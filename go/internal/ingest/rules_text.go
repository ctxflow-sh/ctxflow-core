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
	// maxTextRowsPerRequest is the most texts per request (all spans, markers apart): past it, the texts left are left
	// out, in the order of the tiers below.
	maxTextRowsPerRequest = 10_000

	// OmittedTextKey is the key of the row that stands for the texts of a span left out by the row caps.
	OmittedTextKey = "ctxflow.text.omitted"
	// LaterNotPersonMark is stated among the omitted keys of the row of the texts left out when the newest input message
	// of the person is kept: none of the messages left out that are newer is the person's.
	LaterNotPersonMark = OmittedTextKey + ".later_not_person"
	// LaterAnsweredMark is stated with it when one of them is a reply of the model that answers that message.
	LaterAnsweredMark = OmittedTextKey + ".later_answered"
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

// The order the request's rows are given in, the first tier first: the head of every span that is not a model call,
// such as a turn span, then that of every model call, then the rest of the histories, item texts and the rest. The head
// of a span is its status message, outputs, whole inputs and newest message of the person; its other input messages are
// its history.
const (
	tierTurn = iota
	tierCall
	tierHistory
	tierItem
	tierRest
	tiers // the number of tiers
)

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
	at, tier, group, age, field int
}

// inputMessage is where one message of an input is: its list (the first segments of its indexed keys, or the events)
// and its place in it.
type inputMessage struct {
	list string
	at   int
}

// eventList is the list the input messages kept as events are in.
const eventList = "event"

// inputMessageOf is the input message a text belongs to, and whether the text says that the person wrote it; ok is false
// for any other text.
func inputMessageOf(r rawText) (m inputMessage, person, ok bool) {
	key := r.attribute.Key
	if k, indexed := semconv.ParseIndexedMessageKey(key); indexed {
		if k.Role != semconv.TextInput {
			return m, false, false
		}
		segments := strings.SplitN(semconv.NormalizeKey(key), ".", 3)
		person = k.Field == semconv.MessageRole && semconv.IsPersonRole(valueText(r.attribute.Value))
		return inputMessage{list: segments[0] + "." + segments[1], at: k.Index}, person, true
	}
	// The event of one message: a later event is a newer message.
	if r.location != LocationEvent || !semconv.IsEventTextKey(semconv.TextInput, key) || semconv.IsTextKey(key) {
		return m, false, false
	}
	return inputMessage{list: eventList, at: r.position}, semconv.IsPersonRole(semconv.EventSpeaker(key)), true
}

// newestPersons is the place of the newest message of the person in each list of input messages.
func newestPersons(texts []rawText) map[string]int {
	out := map[string]int{}
	for _, r := range texts {
		if m, person, ok := inputMessageOf(r); ok && person {
			out[m.list] = max(out[m.list], m.at)
		}
	}
	return out
}

func rankText(at int, r rawText, newest map[string]int) rankedText {
	switch textPriority(r) {
	case priorityItem:
		return rankedText{at: at, tier: tierItem}
	case priorityRest:
		return rankedText{at: at, tier: tierRest}
	}
	out := rankedText{at: at, tier: tierTurn, group: groupOutput}
	if r.location == LocationStatus {
		return out
	}
	key := r.attribute.Key
	if m, _, ok := inputMessageOf(r); ok {
		out.group, out.age = groupInputMessage, -m.at
		if person, has := newest[m.list]; !has || person != m.at {
			out.tier = tierHistory
		}
		out.field = fieldOrder(key)
		return out
	}
	event := r.location == LocationEvent
	switch {
	case event && semconv.IsEventTextKey(semconv.TextOutput, key):
	case !event && slices.Contains(semconv.TextKeys(semconv.TextOutput), semconv.NormalizeKey(key)):
	case semconv.IsTextKey(key):
		out.group = groupInput
	}
	return out
}

// fieldOrder is the order of the texts of one indexed message: a message cut by a cap keeps who wrote it, and a part of
// reasoning is never kept without its mark.
func fieldOrder(key string) int {
	k, indexed := semconv.ParseIndexedMessageKey(key)
	switch {
	case !indexed || k.Field == semconv.MessagePartType:
		return 0
	case k.Field == semconv.MessageRole:
		return 1
	}
	return 2
}

// spanContent is the texts of a span before the caps, with what the caps need to know of the span.
type spanContent struct {
	texts     []rawText
	modelCall bool
	started   int64
}

// spanCap is the texts of one span under the row caps: all of them in the order the caps keep them, and how many are.
type spanCap struct {
	texts  []rawText
	ranked []rankedText
	newest map[string]int
	kept   int
	// most is what the cap of a span lets it keep: one row less than the cap when some are left out, for the marker.
	most int
}

func newSpanCap(span spanContent) spanCap {
	out := spanCap{texts: span.texts, ranked: make([]rankedText, len(span.texts)), newest: newestPersons(span.texts), most: len(span.texts)}
	for i, r := range span.texts {
		out.ranked[i] = rankText(i, r, out.newest)
		if span.modelCall && out.ranked[i].tier == tierTurn {
			out.ranked[i].tier = tierCall
		}
	}
	slices.SortStableFunc(out.ranked, func(a, b rankedText) int {
		return cmp.Or(cmp.Compare(a.tier, b.tier), cmp.Compare(a.group, b.group), cmp.Compare(a.age, b.age), cmp.Compare(a.field, b.field))
	})
	if len(span.texts) > maxTextRowsPerSpan {
		out.most = maxTextRowsPerSpan - 1
	}
	return out
}

// capTexts applies the row caps to the texts of the spans of one request: at most maxTextRowsPerSpan texts per span and
// maxTextRowsPerRequest per request, which go to the spans by tier; the histories of the later spans come first. The
// texts of a span that are left out are folded into one OmittedTextKey row with their total size and the keys among them
// that a turn shows. Every text that is kept is kept whole. What the caps leave out is counted in tally.
func capTexts(spans []spanContent, tally *Tally) [][]spantext.Text {
	caps := make([]spanCap, len(spans))
	order := make([]int, len(spans))
	for i, span := range spans {
		caps[i], order[i] = newSpanCap(span), i
	}
	later := slices.Clone(order)
	slices.SortStableFunc(later, func(a, b int) int { return cmp.Or(cmp.Compare(spans[b].started, spans[a].started), cmp.Compare(b, a)) })
	rows := maxTextRowsPerRequest
	for tier := range tiers {
		spansOfTier := order
		if tier == tierHistory {
			spansOfTier = later
		}
		for _, i := range spansOfTier {
			c := &caps[i]
			for c.kept < c.most && rows > 0 && c.ranked[c.kept].tier == tier {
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
			tally.leave(causeTextsPerRequest, "", 1)
		default:
			tally.leave(causeTextsPerSpan, "", 1)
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
		drafts = append(drafts, omittedRow(rest, c.texts, c.newest))
	}
	return drafts
}

func draftOf(r rawText) spantext.Text {
	value := valueText(r.attribute.Value)
	return spantext.Text{Location: r.location, Position: r.position, Key: r.attribute.Key, Value: &value, Bytes: len(value)}
}

// omittedRow stands for the texts left out of the texts of a span, and names all those a turn shows. Its position is one
// more than the highest event index among the input messages kept as events that are left out and that are not newer
// than a kept message of the person, so that a reader places the lost ones before that message; 0 when there is none.
// When that message is kept it also says what the newer lost ones are (see LaterNotPersonMark).
func omittedRow(rest, texts []rawText, newest map[string]int) spantext.Text {
	lost := map[inputMessage]bool{}
	for _, r := range rest {
		if m, _, ok := inputMessageOf(r); ok {
			lost[m] = true
		}
	}
	// later is whether a message is newer than the newest one of the person in its list, and that one is kept.
	later := func(m inputMessage) bool {
		person, has := newest[m.list]
		return has && m.at > person && !lost[inputMessage{list: m.list, at: person}]
	}
	keys := []string{}
	total, position := 0, 0
	for _, r := range rest {
		total += len(valueText(r.attribute.Value))
		if m, _, ok := inputMessageOf(r); ok && m.list == eventList && !later(m) {
			position = max(position, m.at+1)
		}
		if textPriority(r) != priorityRest {
			keys = append(keys, r.attribute.Key)
		}
	}
	keys = append(keys, laterMarks(texts, lost, newest, later)...)
	return spantext.Text{Location: LocationSpan, Position: position, Key: OmittedTextKey, Bytes: total, Truncated: true, OmittedKeys: keys}
}

// laterMarks is the marks of a row of texts left out: none unless every list that lost a message keeps the newest one
// of the person.
func laterMarks(texts []rawText, lost map[inputMessage]bool, newest map[string]int, later func(inputMessage) bool) []string {
	for m := range lost {
		if person, has := newest[m.list]; !has || lost[inputMessage{list: m.list, at: person}] {
			return nil
		}
	}
	if len(lost) == 0 {
		return nil
	}
	messages := inputMessages(texts)
	for m := range lost {
		if later(m) && answers(messages, m) {
			return []string{LaterNotPersonMark, LaterAnsweredMark}
		}
	}
	return []string{LaterNotPersonMark}
}

// messageSays is what the texts of one input message say of it.
type messageSays struct {
	role        string
	text, calls bool
}

// inputMessages is what each input message of the texts of a span says.
func inputMessages(texts []rawText) map[inputMessage]messageSays {
	out := map[inputMessage]messageSays{}
	for _, r := range texts {
		key := r.attribute.Key
		if call, ok := semconv.ParseCallKey(key); ok && call.Role == semconv.TextInput {
			segments := strings.SplitN(semconv.NormalizeKey(key), ".", 3)
			m := inputMessage{list: segments[0] + "." + segments[1], at: call.Index}
			says := out[m]
			says.calls = true
			out[m] = says
			continue
		}
		if r.location == LocationEvent && semconv.IsCallEventKey(semconv.TextInput, key) {
			m := inputMessage{list: eventList, at: r.position}
			says := out[m]
			says.calls = true
			out[m] = says
			continue
		}
		m, _, ok := inputMessageOf(r)
		if !ok {
			continue
		}
		says := out[m]
		k, indexed := semconv.ParseIndexedMessageKey(key)
		switch {
		case !indexed:
			says.role, says.text = semconv.EventSpeaker(key), valueText(r.attribute.Value) != ""
		case k.Field == semconv.MessageRole:
			says.role = valueText(r.attribute.Value)
		case k.Field == semconv.MessageContent:
			says.text = says.text || valueText(r.attribute.Value) != ""
		}
		out[m] = says
	}
	return out
}

// answers is whether a message is a final reply of the model: one with a text that calls no tool, and that no tool
// message or call follows.
func answers(messages map[inputMessage]messageSays, m inputMessage) bool {
	says := messages[m]
	if !semconv.IsModelRole(says.role) || says.calls || !says.text {
		return false
	}
	next, found := messageSays{}, -1
	for other, s := range messages {
		if other.list == m.list && other.at > m.at && (found < 0 || other.at < found) {
			next, found = s, other.at
		}
	}
	return !next.calls && !semconv.IsToolRole(next.role)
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
