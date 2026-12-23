package evals

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
)

const (
	// claimSeconds is how long a reservation of a queue item lasts.
	claimSeconds = int32(10 * time.Minute / time.Second)
	// maxTurnsPerAdd is the most turns one request adds to a queue.
	maxTurnsPerAdd = 500
)

// The statuses of a queue item.
const (
	ItemPending = "pending"
	ItemDone    = "done"
	ItemSkipped = "skipped"
)

// The messages of the errors of the queues.
const (
	queueNotFoundMessage         = "Annotation queue not found"
	conversationNotFoundMessage  = "Conversation not found"
	conversationNotQueuedMessage = "The queue has no turn of this conversation"
	itemNotFoundMessage          = "Queue item not found"
	queueArchivedMessage         = "The queue is archived"
	notHeldMessage               = "You do not hold the reservation of this item"
	itemClosedMessage            = "Only a pending item can be assigned"
	personOnlyMessage            = "Only a person can work a queue: sign in or use a personal token"
	notAskedMessage              = "the queue does not ask for this field"
	notAskableMessage            = "not an active field of an answer that people are offered"
	notAnnotatorMessage          = "not a member of the organization who can annotate"
	oneSelectionMessage          = "give exactly one of traceIds, traces, conversations and conversationRef"
	invalidTraceIDsMessage       = "expected 32 lowercase hex characters"
	cursorNeedsFilter            = "a cursor goes with traces, conversations or conversationRef"
)

var traceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// annotatorRoles are the organization roles that can annotate.
func annotatorRoles() []string {
	var out []string
	for _, r := range auth.Roles() {
		if r.Allows(auth.Permissions{"score": {"annotate"}}) {
			out = append(out, string(r))
		}
	}
	return out
}

// askedFields are the fields a queue asks for now, in its order: an archived field, one no longer offered to people, or
// a text field while the project stores no text, is left out.
func askedFields(q AnnotationQueue, fields fieldIndex, storeText bool) []ScoreConfig {
	out := []ScoreConfig{}
	for _, id := range q.ScoreConfigIds {
		if f, ok := fields.byID[id]; ok && askable(f) && (storeText || f.ValueType != TypeText) {
			out = append(out, f)
		}
	}
	return out
}

// askable reports whether a queue may ask for the field: it holds turns, so the field scores an answer.
func askable(f ScoreConfig) bool {
	return f.ArchivedAt == nil && f.Annotatable && f.AppliesTo == AppliesAnswer
}

// checkAskable is VALIDATION on every id that is not a field a queue may ask for.
func checkAskable(fieldIDs []string, fields fieldIndex) error {
	var issues issueSet
	for i, id := range fieldIDs {
		if f, ok := fields.byID[id]; !ok || !askable(f) {
			issues.add(notAskableMessage, "fieldIds", i)
		}
	}
	return issues.err()
}

// checkAsked is VALIDATION on every input that names a field the queue does not ask for. An input that names no field is
// left to the checks of the write.
func checkAsked(inputs []ScoreInput, asked []ScoreConfig) error {
	var issues issueSet
	for i, in := range inputs {
		name := strings.TrimSpace(in.Field)
		named := in.FieldID != "" || name != ""
		if named && !slices.ContainsFunc(asked, func(f ScoreConfig) bool { return f.ID == in.FieldID || f.Name == name }) {
			issues.add(notAskedMessage, "scores", i, "field")
		}
	}
	return issues.err()
}

// checkTraceIDs is VALIDATION on every id that is not a trace id.
func checkTraceIDs(ids []string) error {
	var issues issueSet
	for i, id := range ids {
		if !traceIDPattern.MatchString(id) {
			issues.add(invalidTraceIDsMessage, "traceIds", i)
		}
	}
	return issues.err()
}
