package ingest

import (
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/evals"
)

// The evaluation results a request carries: span events named as in the GenAI semantic conventions of OpenTelemetry
// (`gen_ai.evaluation.result`). A numeric result from 0 to 1 is a score of its span. The conventions give the label no
// fixed meaning, so a label without a number is not a score. The event stays in the span as any other. Pure.

const (
	evaluationEventName      = "gen_ai.evaluation.result"
	evaluationNameKey        = "gen_ai.evaluation.name"
	evaluationScoreKey       = "gen_ai.evaluation.score.value"
	evaluationLabelKey       = "gen_ai.evaluation.score.label"
	evaluationExplanationKey = "gen_ai.evaluation.explanation"
	overScoresReason         = evaluationEventName + ": over the scores of one request"
)

// evaluationKey is what one request gives one score per: a span and the name of the evaluation.
type evaluationKey struct{ traceID, spanID, name string }

// evaluation is the score of an event, or why the event is not one; cut is true when its comment lost its end.
func evaluation(traceID, spanID string, event Event, storeText bool) (entry evals.Entry, cut bool, problem string) {
	attributes := make(map[string]*AnyValue, len(event.Attributes))
	for _, a := range event.Attributes {
		attributes[a.Key] = a.Value
	}
	name := ""
	if v := attributes[evaluationNameKey]; v != nil && v.String != nil {
		name = strings.TrimSpace(*v.String)
	}
	if name == "" {
		return evals.Entry{}, false, evaluationNameKey + ": missing or not a string"
	}
	number, problem := evaluationNumber(attributes)
	if problem != "" {
		return evals.Entry{}, false, problem
	}
	entry = evals.Entry{Source: evals.SourceAPI}
	entry.TraceID, entry.SpanID, entry.Field, entry.Number = traceID, spanID, name, &number
	if v := attributes[evaluationExplanationKey]; storeText && v != nil && v.String != nil && assertString(*v.String) == nil {
		entry.Comment = cutUTF8(*v.String, maxEvaluationCommentBytes)
		cut = len(entry.Comment) < len(*v.String)
	}
	return entry, cut, ""
}

// evaluationNumber is the score of an evaluation, or why it has none.
func evaluationNumber(attributes map[string]*AnyValue) (float64, string) {
	v := attributes[evaluationScoreKey]
	var number float64
	switch {
	case v == nil && attributes[evaluationLabelKey] != nil:
		return 0, evaluationLabelKey + ": a label without a number"
	case v == nil:
		return 0, evaluationScoreKey + ": missing"
	case v.Double != nil:
		number = *v.Double
	case v.Int != nil:
		number, _ = v.Int.Float64()
	default:
		return 0, evaluationScoreKey + ": not a number"
	}
	// Written this way so that NaN is out too.
	if !(number >= 0 && number <= 1) {
		return 0, evaluationScoreKey + ": outside 0 to 1"
	}
	return number, ""
}

// evaluations collects the scores of the events of a span. Of several events with the same name on one span, the last
// one with a usable value wins; an unusable one is counted. The request keeps the first scores up to its limit, in the
// order of the payload, so that sending it again keeps the same ones; the events over it are counted.
func (b *batchBuilder) evaluations(span Span) {
	traceID, spanID := strings.ToLower(span.TraceID), strings.ToLower(span.SpanID)
	for _, event := range span.Events {
		if event.Name != evaluationEventName {
			continue
		}
		entry, cut, problem := evaluation(traceID, spanID, event, b.storeText)
		if problem != "" {
			b.tally.leave(causeEvaluationUnusable, problem, 1)
			continue
		}
		key := evaluationKey{traceID, spanID, entry.Field}
		if at, seen := b.scored[key]; seen {
			b.out.Evaluations[at], b.cutComments[at] = entry, cut
			continue
		}
		if len(b.out.Evaluations) >= b.limits.MaxScores {
			b.tally.leave(causeEvaluationScores, overScoresReason, 1)
			continue
		}
		b.scored[key], b.cutComments[len(b.out.Evaluations)] = len(b.out.Evaluations), cut
		b.out.Evaluations = append(b.out.Evaluations, entry)
	}
}

// countCutComments counts the scores of the request whose comment was cut.
func (b *batchBuilder) countCutComments() {
	for _, cut := range b.cutComments {
		if cut {
			b.tally.leave(causeCommentBytes, "", 1)
		}
	}
}

// maxEvaluationCommentBytes is the most UTF-8 bytes kept of the explanation of an evaluation: the size of a score comment.
const maxEvaluationCommentBytes = 64 * 1024

// cutUTF8 is the first limit UTF-8 bytes of text, cut at a code point boundary.
func cutUTF8(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	end := limit
	// Back off continuation bytes (10xxxxxx) so the cut never splits a code point.
	for end > 0 && text[end]&0xc0 == 0x80 {
		end--
	}
	return text[:end]
}
