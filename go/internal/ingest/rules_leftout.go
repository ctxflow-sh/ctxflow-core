package ingest

import (
	"strconv"
	"strings"
)

// What the answer to an accepted request says was left out: the partial success of OTLP, a warning with nothing
// rejected. It carries counts, causes and limits only, never a key, a value or an id. Pure.

// cause is why something was left out, in the order the answer names them.
type cause int

const (
	causeTextsPerSpan cause = iota
	causeTextsPerRequest
	causeTextBytes
	causeSpanTextBytes
	causeCommentBytes
	causeUnknownKey
	causeResourceUser
	causeLongKey
	causeAttributeCount
	causeValueSize
	causeURLNotString
	causeDocuments
	causeEvaluationUnusable
	causeEvaluationScores
	causeEvaluationNotStored
	causes // the number of causes
)

// reason is the stored reason a cause counts under; "" for the texts, which environment.ignored_attributes (a count
// of attributes) does not hold: their rows say it.
func (c cause) reason() string {
	switch c {
	case causeTextsPerSpan, causeTextsPerRequest, causeTextBytes, causeSpanTextBytes, causeCommentBytes, causes:
		return ""
	case causeUnknownKey, causeResourceUser:
		return ReasonUnknownKey
	case causeLongKey, causeAttributeCount, causeValueSize, causeURLNotString, causeDocuments:
		return ReasonOverLimit
	case causeEvaluationUnusable, causeEvaluationScores, causeEvaluationNotStored:
		return ReasonUnusableEvaluation
	}
	return ""
}

// describe is what a cause leaves out (singular and plural) and why. No text of it may hold < > & ' " (see succeed).
func (c cause) describe(limits Limits) (one, many, why string) {
	number := strconv.Itoa
	switch c {
	case causeTextsPerSpan:
		return "text left out", "texts left out", "over the limit of " + number(maxTextRowsPerSpan) + " texts per span"
	case causeTextsPerRequest:
		return "text left out", "texts left out", "over the limit of " + number(maxTextRowsPerRequest) + " texts per request"
	case causeTextBytes:
		return "text cut", "texts cut", "over the limit of " + number(maxTextBytesPerAttribute) + " bytes per text"
	case causeSpanTextBytes:
		return "text cut or left out", "texts cut or left out", "over the limit of " + number(maxTextBytesPerSpan) + " bytes of text per span"
	case causeCommentBytes:
		return "evaluation comment cut", "evaluation comments cut", "over the limit of " + number(maxTextBytesPerAttribute) + " bytes per comment"
	case causeUnknownKey:
		return "attribute left out", "attributes left out", "unknown or reserved key"
	case causeResourceUser:
		return "attribute left out", "attributes left out", "a user id is not accepted on a resource"
	case causeLongKey:
		return "attribute left out", "attributes left out", "key longer than " + number(keyChars) + " characters"
	case causeAttributeCount:
		return "attribute left out", "attributes left out", "over the limit of " + number(attributesPerList) + " attributes per list"
	case causeValueSize:
		return "attribute left out", "attributes left out", "value over the limits of " + number(valueChars) + " characters per string, " +
			number(listItems) + " items per list or " + number(keyChars) + " characters per key"
	case causeURLNotString:
		return "attribute left out", "attributes left out", "URL value that is not a string"
	case causeDocuments:
		return "retrieval document left out", "retrieval documents left out", "over the limit of " + number(attributesPerList) +
			" document attributes or " + number(maxDerivedDocuments) + " documents per span"
	case causeEvaluationUnusable:
		return evaluationLeftOut, evaluationsLeftOut, "no usable name or score"
	case causeEvaluationScores:
		return evaluationLeftOut, evaluationsLeftOut, "over the limit of " + number(limits.MaxScores) + " scores per request"
	case causeEvaluationNotStored:
		return evaluationLeftOut, evaluationsLeftOut, "the score could not be stored"
	case causes:
	}
	return "", "", ""
}

const (
	evaluationLeftOut  = "evaluation result left out"
	evaluationsLeftOut = "evaluation results left out"
)

// LeftOut is how much of one accepted request was left out, per cause.
type LeftOut [causes]int64

// message is what was left out, one clause per cause; "" when nothing was.
func (l LeftOut) message(limits Limits) string {
	var clauses []string
	for c, count := range l {
		if count == 0 {
			continue
		}
		one, many, why := cause(c).describe(limits)
		if count > 1 {
			one = many
		}
		clauses = append(clauses, strconv.FormatInt(count, 10)+" "+one+": "+why)
	}
	return strings.Join(clauses, "; ")
}
