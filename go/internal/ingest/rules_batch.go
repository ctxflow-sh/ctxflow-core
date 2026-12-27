package ingest

import (
	"cmp"
	"math/big"
	"regexp"
	"slices"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/evals"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
)

// Result is what one request appends: the ledger batch and the texts stored apart.
type Result struct {
	Batch ledger.Batch
	// Texts is the texts per span; empty without text storage.
	Texts []spantext.SpanTexts
	// Evaluations are the scores of the evaluation events, one per span and name.
	Evaluations []evals.Entry
	// Ignored is what was left out (unknown `ctxflow.*` keys, over a limit, unusable evaluation results).
	Ignored *Tally
}

var (
	idRe    = regexp.MustCompile(`^[0-9a-f]+$`)
	zerosRe = regexp.MustCompile(`^0+$`)
)

func validID(id string, bytes int) bool {
	return len(id) == bytes*2 && idRe.MatchString(id) && !zerosRe.MatchString(id)
}

// checkList validates the known keys of an attribute list against the semantic conventions: `where` names it in the error.
func validateList(where string, list []KeyValue) error {
	attrs, err := attributesToJSON(list, 1)
	if err != nil {
		return err
	}
	problem := semconv.ValidateAttributes(attrs)
	if problem == nil {
		return nil
	}
	path := problem.Path
	if wire.UTF16Len(path) > 120 {
		path = wire.UTF16Prefix(path, 120)
	}
	return reject(where + ": attribute " + path + " " + problem.Message)
}

// trimList is the drops of a list around check (the content check, or the text split that takes content off), in
// this order: unknown and too long keys are left out; then every other attribute, whatever its position, has its
// AnyValue structure checked (one member, int64 range, base64) and its known keys validated against the semantic
// conventions, so an invalid known value rejects the request even when it holds content; then check; last the count
// cap and the value limits on what the ledger keeps.
func trimList(where string, list []KeyValue, tally *Tally, check func([]KeyValue) ([]KeyValue, error), dropKeys map[string]struct{}) (trimmed, error) {
	keys := trimKeys(list, tally, dropKeys)
	if _, err := attributesToPayload(keys.kept, 1); err != nil {
		return trimmed{}, err
	}
	if err := validateList(where, keys.kept); err != nil {
		return trimmed{}, err
	}
	checked, err := check(keys.kept)
	if err != nil {
		return trimmed{}, err
	}
	count := capCount(checked, tally)
	values := trimValues(count.kept, tally)
	return trimmed{kept: values.kept, dropped: keys.dropped + count.dropped + values.dropped}, nil
}

// checkAttributes is a list where content always rejects the request (resource and scope: shared by many spans).
func checkAttributes(where string, list []KeyValue, counter *attributeCounter, tally *Tally, dropKeys map[string]struct{}) (trimmed, error) {
	return trimList(where, list, tally, func(kept []KeyValue) ([]KeyValue, error) {
		return kept, assertNoContent(kept, counter)
	}, dropKeys)
}

// keptAttributes are the attributes the ledger keeps: content goes to content (location and position say where it
// sat) and is left out of the span.
func keptAttributes(where string, list []KeyValue, counter *attributeCounter, tally *Tally, content *[]rawText, location string, position int) (trimmed, error) {
	var split []KeyValue
	result, err := trimList(where, list, tally, func(kept []KeyValue) ([]KeyValue, error) {
		parts, err := splitContent(kept, counter, location == LocationSpan)
		if err != nil {
			return nil, err
		}
		// Before the content: the row cap keeps the first rows, and a part of reasoning must never be kept without its mark.
		*content = append(*content, reasoningMarks(parts, location, position)...)
		for _, attribute := range parts.content {
			// The stored text never holds a URL secret (query, fragment, userinfo).
			for _, safe := range redactURLAttributes([]KeyValue{attribute}, tally) {
				*content = append(*content, rawText{location: location, position: position, attribute: safe})
			}
		}
		split = append(split, parts.content...)
		*content = append(*content, roleCopies(parts, location, position)...)
		return redactURLAttributes(parts.kept, tally), nil
	}, nil)
	if err != nil {
		return trimmed{}, err
	}
	// Hashes and URL parts of what was taken off, added after the caps: they are the core's, not the producer's.
	if location == LocationSpan {
		documents, left := derivedGenAIDocuments(split, tally)
		result.dropped += left
		hashes := append(derivedHashes(split), documents...)
		parts := derivedURLParts(split, result.kept)
		result.kept = append(append(result.kept, hashes...), parts...)
	}
	return result, nil
}

// roleCopies is the roles of the indexed messages that stay on the span and are stored as texts too: they label the
// content in a turn's text, and say who wrote a message with no text.
func roleCopies(parts contentSplit, location string, position int) []rawText {
	var out []rawText
	for _, attribute := range parts.kept {
		if semconv.IsTextCopyKey(attribute.Key) {
			out = append(out, rawText{location: location, position: position, attribute: attribute})
		}
	}
	return out
}

// reasoningMarks is the types of the content parts that hold reasoning, stored as texts beside the text of their part:
// the row tells a reader that the text is not one of the message.
func reasoningMarks(parts contentSplit, location string, position int) []rawText {
	texts := map[semconv.MessageKey]bool{}
	for _, attribute := range parts.content {
		if k, ok := semconv.ParseIndexedMessageKey(attribute.Key); ok && k.Field == semconv.MessageContent {
			texts[k] = true
		}
	}
	var out []rawText
	for _, attribute := range parts.kept {
		k, ok := semconv.ParseIndexedMessageKey(attribute.Key)
		if !ok || k.Field != semconv.MessagePartType || valueText(attribute.Value) != semconv.ReasoningPartType {
			continue
		}
		if k.Field = semconv.MessageContent; texts[k] {
			out = append(out, rawText{location: location, position: position, attribute: attribute})
		}
	}
	return out
}

// eventAttributes is the attributes of a span event, with the text of a known event (`content` of a user message) under
// a key that names the event, so the content gate and the text readers can tell it from any other `content` attribute.
func eventAttributes(e Event) []KeyValue {
	var out []KeyValue
	for i, a := range e.Attributes {
		key, ok := semconv.EventTextKey(e.Name, a.Key)
		if !ok {
			continue
		}
		if out == nil {
			out = slices.Clone(e.Attributes)
		}
		out[i] = KeyValue{Key: key, Value: a.Value}
	}
	if out == nil {
		return e.Attributes
	}
	return out
}

// eventOrder is the order the texts of the events of a span are taken in: that of the events, but for the choices of a
// reply, which take the places of the choice events in the order of their `index`. A reader joins the choices in the
// order their texts were stored.
func eventOrder(events []Event) []int {
	order := make([]int, len(events))
	index := map[int]int64{}
	var places []int
	for i, e := range events {
		order[i] = i
		if e.Name != "gen_ai.choice" {
			continue
		}
		at := slices.IndexFunc(e.Attributes, func(a KeyValue) bool { return a.Key == "index" })
		if at >= 0 && e.Attributes[at].Value.Int != nil {
			index[i] = e.Attributes[at].Value.Int.Int64()
			places = append(places, i)
		}
	}
	ordered := slices.Clone(places)
	slices.SortStableFunc(ordered, func(a, b int) int { return cmp.Compare(index[a], index[b]) })
	for n, place := range places {
		order[place] = ordered[n]
	}
	return order
}

// keptLists are the attribute lists of a span as the ledger keeps them (content taken off), with the attributes left
// out of each one (added to its droppedAttributesCount).
type keptLists struct {
	span   trimmed
	events []trimmed
	links  []trimmed
}

func spanBody(span Span, where string, kept keptLists) (map[string]any, error) {
	traceID, spanID, parentID := strings.ToLower(span.TraceID), strings.ToLower(span.SpanID), strings.ToLower(span.ParentSpanID)
	if !validID(traceID, 16) {
		return nil, reject(where + ": invalid trace id")
	}
	if !validID(spanID, 8) {
		return nil, reject(where + ": invalid span id")
	}
	if parentID != "" && !validID(parentID, 8) {
		return nil, reject(where + ": invalid parent span id")
	}
	attributes, err := attributesToPayload(kept.span.kept, 1)
	if err != nil {
		return nil, err
	}
	events, err := eventBodies(span, kept)
	if err != nil {
		return nil, err
	}
	links, err := linkBodies(span, where, kept)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"traceId": traceID, "spanId": spanID, "parentSpanId": parentID, "traceState": span.TraceState,
		"flags": float64(span.Flags), "name": span.Name, "kind": span.Kind,
		"startTimeUnixNano": span.StartTimeUnixNano, "endTimeUnixNano": span.EndTimeUnixNano,
		"attributes":             attributes,
		"droppedAttributesCount": float64(span.DroppedAttributes) + float64(kept.span.dropped),
		"events":                 events, "droppedEventsCount": float64(span.DroppedEvents),
		"links": links, "droppedLinksCount": float64(span.DroppedLinks),
		"status": map[string]any{"code": span.StatusCode, "message": ""},
	}, nil
}

func eventBodies(span Span, kept keptLists) ([]any, error) {
	out := make([]any, 0, len(span.Events))
	for i, e := range span.Events {
		attributes, err := attributesToPayload(keptAt(kept.events, i).kept, 1)
		if err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"timeUnixNano": e.TimeUnixNano, "name": e.Name, "attributes": attributes,
			"droppedAttributesCount": float64(e.DroppedAttributes) + float64(keptAt(kept.events, i).dropped),
		})
	}
	return out, nil
}

func linkBodies(span Span, where string, kept keptLists) ([]any, error) {
	out := make([]any, 0, len(span.Links))
	for i, l := range span.Links {
		traceID, spanID := strings.ToLower(l.TraceID), strings.ToLower(l.SpanID)
		if !validID(traceID, 16) || !validID(spanID, 8) {
			return nil, reject(where + ": invalid id in link " + itoa(i))
		}
		attributes, err := attributesToPayload(keptAt(kept.links, i).kept, 1)
		if err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"traceId": traceID, "spanId": spanID, "traceState": l.TraceState, "attributes": attributes,
			"droppedAttributesCount": float64(l.DroppedAttributes) + float64(keptAt(kept.links, i).dropped),
			"flags":                  float64(l.Flags),
		})
	}
	return out, nil
}

func keptAt(list []trimmed, i int) trimmed {
	if i < len(list) {
		return list[i]
	}
	return trimmed{}
}

// assertCounts counts spans, events and links before any body is built; over a cap is TooLargeError.
func assertCounts(request *TraceRequest, limits Limits) error {
	spans, events, links := 0, 0, 0
	for _, resource := range request.ResourceSpans {
		for _, scope := range resource.ScopeSpans {
			spans += len(scope.Spans)
			for _, span := range scope.Spans {
				events += len(span.Events)
				links += len(span.Links)
			}
			switch {
			case spans > maxSpans:
				return tooLarge("too many spans")
			case events > limits.MaxEvents:
				return tooLarge("too many span events")
			case links > limits.MaxLinks:
				return tooLarge("too many span links")
			}
		}
	}
	return nil
}

func gate(t trimmed) trimmed { return trimmed{kept: WithoutGated(t.kept), dropped: t.dropped} }

// keptOf is what the ledger keeps of a list: gated keys only when the project stores text.
func keptOf(t trimmed, storeText bool) []KeyValue {
	if storeText {
		return t.kept
	}
	return WithoutGated(t.kept)
}

// splitSpan is the attribute lists of a span as the ledger keeps them and the content taken off them (span, events,
// links, then the status message).
func splitSpan(span Span, where string, counter *attributeCounter, tally *Tally, storeText bool) (keptLists, []rawText, error) {
	var content []rawText
	var kept keptLists
	var err error
	if kept.span, err = keptAttributes(where, span.Attributes, counter, tally, &content, LocationSpan, 0); err != nil {
		return kept, nil, err
	}
	kept.events = make([]trimmed, len(span.Events))
	for _, i := range eventOrder(span.Events) {
		t, err := keptAttributes(where+" event "+itoa(i), eventAttributes(span.Events[i]), counter, tally, &content, LocationEvent, i)
		if err != nil {
			return kept, nil, err
		}
		kept.events[i] = t
	}
	for i, l := range span.Links {
		t, err := keptAttributes(where+" link "+itoa(i), l.Attributes, counter, tally, &content, LocationLink, i)
		if err != nil {
			return kept, nil, err
		}
		kept.links = append(kept.links, t)
	}
	if !storeText {
		// `gated` keys (titles) are not content, but without text storage they never reach the ledger.
		kept.span = gate(kept.span)
		for i := range kept.events {
			kept.events[i] = gate(kept.events[i])
		}
		for i := range kept.links {
			kept.links[i] = gate(kept.links[i])
		}
	}
	if span.StatusMessage != "" {
		message := span.StatusMessage
		content = append(content, rawText{location: LocationStatus, attribute: stringAttr(StatusMessageKey, message)})
	}
	return kept, content, nil
}

// storableDrafts splits the texts of a span in contents; a text the database cannot store rejects the request.
// *hashes is the content hashes the request has left.
func storableDrafts(drafts []spantext.Text, hashes *int) error {
	for i := range drafts {
		if err := storableText(drafts[i]); err != nil {
			return err
		}
		splitDraft(&drafts[i], hashes)
	}
	return nil
}

// isModelCall is whether the attributes of a span say that it is a call of a model.
func isModelCall(attributes []KeyValue) bool {
	return semconv.IsModelCall(func(key string) (string, bool) {
		i := slices.IndexFunc(attributes, func(a KeyValue) bool { return a.Key == key })
		if i < 0 || attributes[i].Value == nil || attributes[i].Value.String == nil {
			return "", false
		}
		return *attributes[i].Value.String, true
	})
}

// startMillis is the start of a span from its startTimeUnixNano in milliseconds; 0 when it did not say.
func startMillis(span Span) int64 {
	n, _ := new(big.Int).SetString(span.StartTimeUnixNano, 10)
	ms := new(big.Int).Quo(n, big.NewInt(1_000_000))
	if ms.Sign() > 0 && ms.IsInt64() {
		return ms.Int64()
	}
	return 0
}

type batchBuilder struct {
	limits    Limits
	storeText bool
	counter   attributeCounter
	tally     *Tally
	hashes    int
	// content is the texts of each span of out.Texts before the row caps, which are those of the request.
	content []spanContent
	out     Result
	// scored is the position in out.Evaluations of each span and evaluation name.
	scored map[evaluationKey]int
	// cutComments says, per position in out.Evaluations, whether its comment was cut.
	cutComments map[int]bool
}

// ToLedgerBatch checks the whole request and returns what to append, or a RejectionError (400) or TooLargeError (413). The
// content of spans, events and links and the status message are taken off the span; with storeText they are returned
// as Texts, without it they are dropped and the span is accepted all the same. Content in a resource or scope is
// rejected (they are shared by many spans and stored once). A known attribute with an invalid value, a bad id or
// timestamp, or an unstorable string reject everything, so nothing is written. Unknown `ctxflow.*` keys and keys over
// the length limit are left out first; every other attribute is checked, then the ledger keeps at most the count and
// value limits. What is left out is counted in Ignored and never stored.
func ToLedgerBatch(request *TraceRequest, storeText bool, limits Limits) (Result, error) {
	if err := assertCounts(request, limits); err != nil {
		return Result{}, err
	}
	b := &batchBuilder{limits: limits, storeText: storeText, tally: NewTally(), hashes: maxHashesPerRequest, scored: map[evaluationKey]int{}, cutComments: map[int]bool{}}
	b.out.Ignored = b.tally
	for _, resource := range request.ResourceSpans {
		if err := b.resource(resource); err != nil {
			return Result{}, err
		}
	}
	for _, list := range [][]any{b.out.Batch.Resources, b.out.Batch.Scopes} {
		for _, payload := range list {
			if err := assertStorable(payload); err != nil {
				return Result{}, err
			}
		}
	}
	if err := b.texts(); err != nil {
		return Result{}, err
	}
	b.countCutComments()
	return b.out, nil
}

// texts puts the texts of every span under the row caps.
func (b *batchBuilder) texts() error {
	for i, drafts := range capTexts(b.content, b.tally) {
		if err := storableDrafts(drafts, &b.hashes); err != nil {
			return err
		}
		b.out.Texts[i].Texts = drafts
	}
	return nil
}

func (b *batchBuilder) resource(resource ResourceSpans) error {
	attributes, err := checkAttributes("resource", resource.Resource.Attributes, &b.counter, b.tally, resourceIgnoredKeys)
	if err != nil {
		return err
	}
	payloadAttrs, err := attributesToPayload(keptOf(attributes, b.storeText), 1)
	if err != nil {
		return err
	}
	b.out.Batch.Resources = append(b.out.Batch.Resources, map[string]any{
		"attributes":             payloadAttrs,
		"droppedAttributesCount": float64(resource.Resource.DroppedAttributes) + float64(attributes.dropped),
		"schemaUrl":              resource.SchemaURL,
	})
	resourceRef := len(b.out.Batch.Resources) - 1
	for _, scope := range resource.ScopeSpans {
		if err := b.scope(scope, resourceRef); err != nil {
			return err
		}
	}
	return nil
}

func (b *batchBuilder) scope(scope ScopeSpans, resourceRef int) error {
	attributes, err := checkAttributes("scope", scope.Scope.Attributes, &b.counter, b.tally, nil)
	if err != nil {
		return err
	}
	payloadAttrs, err := attributesToPayload(keptOf(attributes, b.storeText), 1)
	if err != nil {
		return err
	}
	b.out.Batch.Scopes = append(b.out.Batch.Scopes, map[string]any{
		"name": scope.Scope.Name, "version": scope.Scope.Version, "attributes": payloadAttrs,
		"droppedAttributesCount": float64(scope.Scope.DroppedAttributes) + float64(attributes.dropped),
		"schemaUrl":              scope.SchemaURL,
	})
	scopeRef := len(b.out.Batch.Scopes) - 1
	for _, span := range scope.Spans {
		if err := b.span(span, resourceRef, scopeRef); err != nil {
			return err
		}
	}
	return nil
}

func (b *batchBuilder) span(span Span, resourceRef, scopeRef int) error {
	where := "span " + itoa(len(b.out.Batch.Spans))
	if len(b.out.Batch.Spans) >= maxSpans {
		return tooLarge("too many spans")
	}
	kept, content, err := splitSpan(span, where, &b.counter, b.tally, b.storeText)
	if err != nil {
		return err
	}
	body, err := spanBody(span, where, kept)
	if err != nil {
		return err
	}
	if err := assertStorable(body); err != nil {
		return err
	}
	b.out.Batch.Spans = append(b.out.Batch.Spans, ledger.BatchSpan{Resource: resourceRef, Scope: scopeRef, Span: body})
	b.evaluations(span)
	if b.storeText && len(content) > 0 {
		b.content = append(b.content, spanContent{texts: content, modelCall: isModelCall(span.Attributes), started: startMillis(span)})
		b.out.Texts = append(b.out.Texts, spantext.SpanTexts{
			Span: len(b.out.Batch.Spans) - 1, TraceID: strings.ToLower(span.TraceID), SpanID: strings.ToLower(span.SpanID),
			StartedMS: startMillis(span),
		})
	}
	return nil
}
