package evals

import (
	"encoding/base64"
	"encoding/json"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
)

// The sources of a score.
const (
	SourceAPI     = "api"      // a service key
	SourceJudge   = "judge"    // an evaluator
	SourceHuman   = "human"    // a signed-in person or a personal token
	SourceEndUser = "end_user" // a user of the application
)

const (
	// maxTextBytes is the largest text value or comment, in UTF-8 bytes: the size of a stored text.
	maxTextBytes = 64 * 1024
	// maxRefLength is the longest trace id, span id, item ref and author, in UTF-16 code units: the bound of the keys
	// of the span tables. They are part of an index key, so they cannot be unbounded.
	maxRefLength = 256
	// lockBuckets is the number of advisory locks the writers of one environment share: a transaction takes at most
	// this many, whatever the number of traces it writes.
	lockBuckets = 256
)

// The messages of the errors of the scores.
const (
	scoreNotFoundMessage       = "Score not found"
	environmentNotFoundMessage = "Environment not found"
	traceNotFoundMessage       = "Trace not found"
	notYourScoreMessage        = "Only an admin can delete the score of someone else"
	textNotStoredMessage       = "This project does not store text, so a text field cannot be scored"
	unstorableMessage          = "must be valid UTF-8 text without U+0000"
)

// Target is what a score points to: a whole trace (no span), a span, or one item of a span.
type Target struct{ TraceID, SpanID, ItemRef string }

// ScoreInput is one score to write. The field is named by id or by name, and exactly one of the values is set.
type ScoreInput struct {
	Target
	FieldID, Field string
	Number         *float64
	Like           *bool
	Text           *string
	Comment        string
}

// scoreValue is a checked value in the form the table holds it: a number (like is 1, dislike 0) or a text.
type scoreValue struct {
	number *float64
	text   *string
}

// issueSet collects the failed fields of a VALIDATION error.
type issueSet []apierr.ValidationIssue

func (s *issueSet) add(message string, path ...any) {
	*s = append(*s, apierr.ValidationIssue{Path: path, Message: message})
}

func (s issueSet) err() error {
	if len(s) == 0 {
		return nil
	}
	return apierr.NewValidation(s)
}

// storable reports whether the database can hold s: valid UTF-8 without U+0000.
func storable(s string) bool { return utf8.ValidString(s) && !strings.ContainsRune(s, 0) }

// checkStorable is VALIDATION on the field name when the database cannot hold value.
func checkStorable(name, value string) error {
	var issues issueSet
	if !storable(value) {
		issues.add(unstorableMessage, name)
	}
	return issues.err()
}

// checkRef adds an issue when a key of a score (trace id, span id, item ref, author) cannot be stored.
func checkRef(issues *issueSet, value string, path ...any) {
	switch {
	case !storable(value):
		issues.add(unstorableMessage, path...)
	case len(utf16.Encode([]rune(value))) > maxRefLength:
		issues.add("expected length <= "+strconv.Itoa(maxRefLength), path...)
	}
}

// checkTarget adds the issues of the target of the score at position i.
func checkTarget(issues *issueSet, t Target, i int) {
	if t.TraceID == "" {
		issues.add("expected length >= 1", "scores", i, "traceId")
	}
	if t.ItemRef != "" && t.SpanID == "" {
		issues.add("an item needs the span it belongs to", "scores", i, "spanId")
	}
	checkRef(issues, t.TraceID, "scores", i, "traceId")
	checkRef(issues, t.SpanID, "scores", i, "spanId")
	checkRef(issues, t.ItemRef, "scores", i, "itemRef")
}

// checkText adds an issue when a text value or a comment cannot be stored.
func checkText(issues *issueSet, value string, path ...any) {
	switch {
	case !storable(value):
		issues.add(unstorableMessage, path...)
	case len(value) > maxTextBytes:
		issues.add("expected at most "+strconv.Itoa(maxTextBytes)+" bytes", path...)
	}
}

// valueTypeOf is the value type of the input; false unless exactly one value is set.
func valueTypeOf(in ScoreInput) (string, bool) {
	var types []string
	if in.Number != nil {
		types = append(types, TypeNumber)
	}
	if in.Like != nil {
		types = append(types, TypeLike)
	}
	if in.Text != nil {
		types = append(types, TypeText)
	}
	if len(types) != 1 {
		return "", false
	}
	return types[0], true
}

// valueOf checks the value of the score at position i against the type of its field.
func valueOf(issues *issueSet, in ScoreInput, fieldType string, i int) scoreValue {
	given, ok := valueTypeOf(in)
	if !ok {
		issues.add("give exactly one of number, like and text", "scores", i)
		return scoreValue{}
	}
	if given != fieldType {
		issues.add("the field takes a "+fieldType+" value", "scores", i, given)
		return scoreValue{}
	}
	switch given {
	case TypeNumber:
		if !(*in.Number >= 0 && *in.Number <= 1) {
			issues.add("expected number between 0 and 1", "scores", i, "number")
		}
		return scoreValue{number: in.Number}
	case TypeLike:
		n := 0.0
		if *in.Like {
			n = 1
		}
		return scoreValue{number: &n}
	}
	if *in.Text == "" {
		issues.add("expected length >= 1", "scores", i, "text")
	}
	checkText(issues, *in.Text, "scores", i, "text")
	return scoreValue{text: in.Text}
}

// writerLocks are the advisory locks of the writers of the traces, in the order every writer takes them.
func writerLocks(environmentID string, traceIDs []string) []string {
	keys := make([]string, 0, len(traceIDs))
	for _, id := range traceIDs {
		h := fnv.New32a()
		_, _ = h.Write([]byte(id)) // a hash never fails to write
		keys = append(keys, "score:"+environmentID+":"+strconv.FormatUint(uint64(h.Sum32()%lockBuckets), 10))
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// textExpired reports whether the text of a score is past the retention of its project: swept already, or old enough.
// A score with no text is never expired.
func textExpired(s Score, textAfter time.Time) bool {
	if s.TextExpiredAt != nil {
		return true
	}
	return (s.Comment != nil || s.ValueText != nil) && s.CreatedAt.Before(textAfter)
}

// visible is the score as a reader may see it: without the text past the retention.
func visible(s Score, textAfter time.Time) Score {
	if textExpired(s, textAfter) {
		s.Comment, s.ValueText = nil, nil
	}
	return s
}

// sameContent reports whether a write would change nothing in the current score.
func sameContent(current Score, value scoreValue, comment *string) bool {
	return ptrx.Equal(current.ValueNum, value.number) && ptrx.Equal(current.ValueText, value.text) && ptrx.Equal(current.Comment, comment)
}

// pageCursor is the position after a page and the window the page was read over.
type pageCursor struct {
	From time.Time `json:"f"`
	To   time.Time `json:"t"`
	At   time.Time `json:"a"`
	ID   string    `json:"i"`
}

func encodePageCursor(c pageCursor) string {
	raw, err := json.Marshal(c)
	if err != nil {
		return "" // unreachable: times of the database and a string
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// parseScoreID accepts the canonical form of a score id only.
func parseScoreID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, r := range id {
		dash := i == 8 || i == 13 || i == 18 || i == 23
		if dash != (r == '-') || (!dash && !strings.ContainsRune("0123456789abcdefABCDEF", r)) {
			return false
		}
	}
	return true
}

func decodePageCursor(text string) (pageCursor, error) {
	var c pageCursor
	raw, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil || json.Unmarshal(raw, &c) != nil || !parseScoreID(c.ID) || c.At.IsZero() {
		var issues issueSet
		issues.add("invalid cursor", "cursor")
		return pageCursor{}, issues.err()
	}
	return c, nil
}
