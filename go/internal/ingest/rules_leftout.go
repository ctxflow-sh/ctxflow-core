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
	causeUnknownKey cause = iota
	causeResourceUser
	causeLongKey
	causeValueSize
	causeURLNotString
	causeEvaluationUnusable
	causeEvaluationNotStored
	causes // the number of causes
)

// reason is the stored reason a cause counts under; "" for what environment.ignored_attributes (a count of
// attributes) does not hold.
func (c cause) reason() string {
	switch c {
	case causes:
		return ""
	case causeUnknownKey, causeResourceUser:
		return ReasonUnknownKey
	case causeLongKey, causeValueSize, causeURLNotString:
		return ReasonOverLimit
	case causeEvaluationUnusable, causeEvaluationNotStored:
		return ReasonUnusableEvaluation
	}
	return ""
}

// describe is what a cause leaves out (singular and plural) and why. No text of it may hold < > & ' " (see succeed).
func (c cause) describe() (one, many, why string) {
	number := strconv.Itoa
	switch c {
	case causeUnknownKey:
		return "attribute left out", "attributes left out", "unknown or reserved key"
	case causeResourceUser:
		return "attribute left out", "attributes left out", "a user id is not accepted on a resource"
	case causeLongKey:
		return "attribute left out", "attributes left out", "key longer than " + number(keyChars) + " characters"
	case causeValueSize:
		return "attribute left out", "attributes left out", "value over " + number(valueChars/1024) + " KiB"
	case causeURLNotString:
		return "attribute left out", "attributes left out", "URL value that is not a string"
	case causeEvaluationUnusable:
		return evaluationLeftOut, evaluationsLeftOut, "no usable name or score"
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
func (l LeftOut) message() string {
	var clauses []string
	for c, count := range l {
		if count == 0 {
			continue
		}
		one, many, why := cause(c).describe()
		if count > 1 {
			one = many
		}
		clauses = append(clauses, strconv.FormatInt(count, 10)+" "+one+": "+why)
	}
	return strings.Join(clauses, "; ")
}
