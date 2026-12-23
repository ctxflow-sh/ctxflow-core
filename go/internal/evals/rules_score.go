package evals

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/names"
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
	// lockBuckets is the number of advisory locks one writer of an environment has: a transaction takes at most this
	// many, whatever the number of traces it writes.
	lockBuckets = 64
	// maxPageTextBytes ends a page of scores early when their texts and comments add up to more: a page holds at most
	// this plus one score.
	maxPageTextBytes = 1 << 20
)

// The messages of the errors of the scores.
const (
	scoreNotFoundMessage       = "Score not found"
	environmentNotFoundMessage = "Environment not found"
	traceNotFoundMessage       = "Trace not found"
	notYourScoreMessage        = "Only an owner or admin can delete a score that is not your own"
	textNotStoredMessage       = "This project does not store text, so a text field cannot be scored"
	conversationNotFound       = "Conversation not found"
	conversationHeldMessage    = "This conversation cannot be scored: an end user who took part in it has a pending erasure. " +
		"Its scores are hidden until the erasure is cancelled, and are deleted when it closes."
	erasureStartedMessage = "No conversation of this environment can be scored while an end-user erasure is being carried out. " +
		"Try again when it has closed."
	oneTargetMessage  = "give exactly one of traceId and conversationRef"
	unstorableMessage = "must be valid UTF-8 text without U+0000"
)

// Target is what a score points to: a whole trace (no span), a span, one item of a span, or a whole conversation
// (ConversationRef, alone).
type Target struct{ TraceID, SpanID, ItemRef, ConversationRef string }

// appliesTo is the kind of field that can score the target.
func (t Target) appliesTo() string {
	if t.ConversationRef != "" {
		return AppliesConversation
	}
	return AppliesAnswer
}

// lockID is what the writers of the target take turns on.
func (t Target) lockID() string { return cmp.Or(t.ConversationRef, t.TraceID) }

// targetOf is the target of a stored score.
func targetOf(s Score) Target {
	return Target{TraceID: ptrx.Or(s.TraceID), SpanID: s.SpanID, ItemRef: s.ItemRef, ConversationRef: ptrx.Or(s.ConversationRef)}
}

// conversationRefPattern is the form of the public ref of a conversation: no other text, such as an id of the
// application, is stored as one.
var conversationRefPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)

// ScoreInput is one score to write. The field is named by id or by name, and exactly one of the values is set.
type ScoreInput struct {
	Target
	FieldID, Field string
	Number         *float64
	Like           *bool
	Text           *string
	Comment        string
}

// Entry is one score with who gives it.
type Entry struct {
	ScoreInput
	Source, Author string
}

// scoreKey is what a current score is unique by.
type scoreKey struct {
	Target
	configID, source, author string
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

// invalidAt is a VALIDATION error with one issue.
func invalidAt(message string, path ...any) error {
	var issues issueSet
	issues.add(message, path...)
	return issues.err()
}

// trimName is the name trimmed and checked: not too long, and one the database can hold.
func trimName(name string) (string, error) {
	name, err := names.Trim(name, maxNameLength)
	if err != nil {
		return "", err
	}
	return name, checkStorable("name", name)
}

// storable reports whether the database can hold s: valid UTF-8 without U+0000.
func storable(s string) bool { return utf8.ValidString(s) && !strings.ContainsRune(s, 0) }

// checkStorable is VALIDATION on the field name when the database cannot hold value.
func checkStorable(name, value string) error {
	if !storable(value) {
		return invalidAt(unstorableMessage, name)
	}
	return nil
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
	switch {
	case t.ConversationRef == "" && t.TraceID == "":
		issues.add("expected length >= 1", "scores", i, "traceId")
	case t.ConversationRef != "" && t != (Target{ConversationRef: t.ConversationRef}):
		issues.add(oneTargetMessage, "scores", i, "conversationRef")
	case t.ConversationRef != "" && !conversationRefPattern.MatchString(t.ConversationRef):
		issues.add("expected the ref of a conversation", "scores", i, "conversationRef")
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

// writerLocks are the advisory locks of one writer (source and author) on the traces, in the order it takes them. Only
// writes of the same source and author can collide on a score, so no other writer waits for them.
func writerLocks(environmentID, source, author string, traceIDs []string) []string {
	// No part can hold U+0000, and hashtextextended takes no such text: the unit separator keeps the parts apart.
	prefix := strings.Join([]string{"score", environmentID, source, author, ""}, "\x1f")
	keys := make([]string, 0, len(traceIDs))
	for _, id := range traceIDs {
		h := fnv.New32a()
		_, _ = h.Write([]byte(id)) // a hash never fails to write
		keys = append(keys, prefix+strconv.FormatUint(uint64(h.Sum32()%lockBuckets), 10))
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// entryLocks are the writer locks of the entries at the positions, every writer's in one order.
func entryLocks(environmentID string, entries []Entry, positions []int) []string {
	var keys []string
	for _, i := range positions {
		e := entries[i]
		keys = append(keys, writerLocks(environmentID, e.Source, e.Author, []string{e.lockID()})...)
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// Failed is an entry of a partial write that was not stored.
type Failed struct {
	// Index is the position of the entry.
	Index  int
	Reason string
	// Summary is the reason with no text of the caller's, to count refusals by.
	Summary string
	// Erased is true when a pending erasure hides the trace or the author.
	Erased bool
}

func newFailed(index int, reason string) Failed {
	return Failed{Index: index, Reason: reason, Summary: reason}
}

const (
	archivedSummary   = "the field is archived"
	repeatedMessage   = "the same field is scored twice for this target"
	fieldLimitMessage = "the project has its maximum number of score fields"
)

// reasonOf says in one line why an entry was refused.
func reasonOf(err error) string {
	domain, ok := errors.AsType[*apierr.Error](err)
	if !ok {
		return err.Error()
	}
	if domain.Code == apierr.LimitExceeded {
		return fieldLimitMessage
	}
	data, ok := domain.Data.(apierr.ValidationData)
	if !ok {
		return domain.Message
	}
	reasons := make([]string, len(data.Issues))
	for i, issue := range data.Issues {
		reasons[i] = issue.Message
		// A path is `scores`, the position and, for one property, its name.
		if len(issue.Path) > 2 {
			reasons[i] = fmt.Sprint(issue.Path[len(issue.Path)-1]) + ": " + issue.Message
		}
	}
	return strings.Join(reasons, "; ")
}

// RefusedError names the entries a write cannot store. Nothing is written: the caller may write the others.
type RefusedError struct {
	// Erased are the positions of the entries whose trace or author a pending erasure hides, and of the ones of a
	// conversation that does not exist.
	Erased []int
	// Conversation says that the erased entries are of conversations.
	Conversation bool
	// Repeated are the positions of the entries that score a field of a target already scored by an earlier one.
	Repeated []int
}

// Error implements error.
func (e *RefusedError) Error() string { return "refused scores: " + e.Unwrap().Error() }

// Unwrap is the error of the API: NOT_FOUND when a trace is hidden, else VALIDATION on the repeated entries.
func (e *RefusedError) Unwrap() error {
	if len(e.Erased) > 0 {
		names := make([]string, len(e.Erased))
		for i, at := range e.Erased {
			names[i] = "scores[" + strconv.Itoa(at) + "]"
		}
		message := traceNotFoundMessage
		if e.Conversation {
			message = conversationNotFound
		}
		return apierr.NewNotFound(message + ": " + strings.Join(names, ", "))
	}
	var issues issueSet
	for _, at := range e.Repeated {
		issues.add(repeatedMessage, "scores", at)
	}
	return issues.err()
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

// pageKey is what a page needs of a score before its texts are read.
type pageKey struct {
	ID        string
	CreatedAt time.Time
	TextBytes int32
}

// pageSize is the number of keys the page takes: at most limit, and no more once their texts pass maxPageTextBytes.
func pageSize(keys []pageKey, limit int) int {
	n, bytes := 0, 0
	for n < min(len(keys), limit) {
		bytes += int(keys[n].TextBytes)
		if n > 0 && bytes > maxPageTextBytes {
			break
		}
		n++
	}
	return n
}

// pageCursor is the position after a page, and the window and filters the page was read with.
type pageCursor struct {
	From    time.Time `json:"f"`
	To      time.Time `json:"t"`
	At      time.Time `json:"a"`
	ID      string    `json:"i"`
	Filters string    `json:"q"`
}

func encodePageCursor(c pageCursor) string {
	raw, err := json.Marshal(c)
	if err != nil {
		return "" // unreachable: times of the database and strings
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// parseUUID accepts the canonical form of an id only.
func parseUUID(id string) bool {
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

func invalidCursor() error { return invalidAt("invalid cursor", "cursor") }

func decodePageCursor(text string) (pageCursor, error) {
	var c pageCursor
	raw, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil || json.Unmarshal(raw, &c) != nil || !parseUUID(c.ID) || c.At.IsZero() {
		return pageCursor{}, invalidCursor()
	}
	return c, nil
}
