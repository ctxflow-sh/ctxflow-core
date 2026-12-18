package erasure

import (
	"slices"
	"strings"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// The pure rules of the end-user erasure: what a user owns inside candidate traces, per turn, and how the search result
// is put together. The erasure is per trace (it takes a whole trace), but the counts are per turn: a user's turns are the
// turns whose resolved end user is that user, and their spans are the spans labelled with those turns. Other users'
// turns, turns that resolve to no user and spans outside any turn are never counted as the user's; they are reported
// apart, because the erasure takes them too. The reference is server/erasure/erasure.rules.ts.

const (
	// MaxLabeledTraces is the most traces per environment that the search labels; the rest make the result partial.
	MaxLabeledTraces = 2000
	// SharedUsersShown is the most other end users the search lists.
	SharedUsersShown = 20
	// conversationsShown is the conversation refs kept per other user.
	conversationsShown = 5
	// MaxTracesPerLoad is the most traces one LabelTraces call is given.
	MaxTracesPerLoad = 100
)

// Scope is who asks, for what: the tenant is the caller's, never the client's.
type Scope struct {
	TenantID  string
	ProjectID string
}

// LabeledSpan is a span of a trace as the turn labelling sees it.
type LabeledSpan struct {
	SpanID string
	// EndUserRef is the end user marked on the span.
	EndUserRef *string
	// Turn is the span id of the turn the span belongs to, nil when it is outside any turn.
	Turn *string
}

// LabeledTurn is a turn of a trace with the end user and conversation it resolves to.
type LabeledTurn struct {
	TurnSpanID   string
	EndUser      *string
	Conversation *string
}

// LabeledTrace is a trace with the latest version of its spans, labelled by the shared rule of the conversation pages.
type LabeledTrace struct {
	Spans []LabeledSpan
	Turns []LabeledTurn
}

// OtherUser is another end-user id marked in the traces, with the turns that resolve to it.
type OtherUser struct {
	UserRef string
	// Turns is the turns of the traces that resolve to this user (0 when none does).
	Turns         int
	Conversations []string
}

// Turns is the user's share of a set of traces.
type Turns struct {
	Turns         int
	Conversations int
	Spans         int
	// UnresolvedTurns is the turns of the traces that resolve to no end user (they can include the user's own).
	UnresolvedTurns int
	// Others is the other end-user ids marked on any span of the traces.
	Others []OtherUser
	// Partial is true when the traces were more than MaxLabeledTraces: the numbers are a lower bound.
	Partial bool
}

// turnsAcc is the working state of one environment's count.
type turnsAcc struct {
	out           Turns
	conversations map[string]struct{}
	others        []*OtherUser
	otherIndex    map[string]*OtherUser
}

func newTurnsAcc(traceCount int) *turnsAcc {
	return &turnsAcc{
		out:           Turns{Partial: traceCount > MaxLabeledTraces},
		conversations: map[string]struct{}{},
		otherIndex:    map[string]*OtherUser{},
	}
}

// labeledTraceIDs is the traces a count reads at most.
func labeledTraceIDs(ids []string) []string {
	return ids[:min(len(ids), MaxLabeledTraces)]
}

func (a *turnsAcc) other(ref string) *OtherUser {
	o, ok := a.otherIndex[ref]
	if !ok {
		o = &OtherUser{UserRef: ref, Conversations: []string{}}
		a.otherIndex[ref] = o
		a.others = append(a.others, o)
	}
	return o
}

// addOtherTurn records a turn of another user (at most a few conversation refs each).
func (a *turnsAcc) addOtherTurn(ref string, conversation *string) {
	o := a.other(ref)
	o.Turns++
	if conversation != nil && !slices.Contains(o.Conversations, *conversation) && len(o.Conversations) < conversationsShown {
		o.Conversations = append(o.Conversations, *conversation)
	}
}

// addTrace adds one labelled trace: the user's turns and spans, and everyone else found in it.
func (a *turnsAcc) addTrace(userID string, t LabeledTrace) {
	mine := map[string]bool{}
	for _, turn := range t.Turns {
		switch {
		case turn.EndUser != nil && *turn.EndUser == userID:
			a.out.Turns++
			mine[turn.TurnSpanID] = true
			if turn.Conversation != nil {
				a.conversations[*turn.Conversation] = struct{}{}
			}
		case turn.EndUser == nil:
			a.out.UnresolvedTurns++
		default:
			a.addOtherTurn(*turn.EndUser, turn.Conversation)
		}
	}
	for _, s := range t.Spans {
		if s.EndUserRef != nil && *s.EndUserRef != userID {
			a.other(*s.EndUserRef)
		}
		if s.Turn != nil && mine[*s.Turn] {
			a.out.Spans++
		}
	}
}

// finish is the result once every trace is added.
func (a *turnsAcc) finish() Turns {
	a.out.Conversations = len(a.conversations)
	a.out.Others = make([]OtherUser, len(a.others))
	for i, o := range a.others {
		a.out.Others[i] = *o
	}
	return a.out
}

// SearchRow is one environment of the search: the traces found and the user's own counts in them.
type SearchRow struct {
	Environment   string
	Traces        int
	Spans         int
	Conversations int
	Turns         int
}

// SharedUser is another end user found in the traces of the user, in one environment.
type SharedUser struct {
	Environment   string
	UserRef       string
	Turns         int
	Conversations []string
}

// Shared is what else the traces of the user hold (erased with them).
type Shared struct {
	Users           []SharedUser
	UsersMore       int
	UnresolvedTurns int
	Partial         bool
}

// Pending is a pending erasure of the user, as the search reports it.
type Pending struct {
	RequestedAt time.Time
	// EraseAt is when the physical erase may start.
	EraseAt time.Time
}

// SearchResult is what a project holds for one end user.
type SearchResult struct {
	UserID  string
	Rows    []SearchRow
	Shared  Shared
	Pending *Pending
}

// collator orders text like JavaScript's localeCompare with the default locale.
var collator = collate.New(language.Und)

// compareText orders two strings the way localeCompare does.
func compareText(a, b string) int { return collator.CompareString(a, b) }

// searchResult puts the per-environment rows and the shared users together: the users that share the traces, most
// turns first.
func searchResult(userID string, rows []SearchRow, users []SharedUser, unresolved int, partial bool, pending *Pending) SearchResult {
	slices.SortStableFunc(users, func(a, b SharedUser) int {
		if a.Turns != b.Turns {
			return b.Turns - a.Turns
		}
		if c := compareText(a.UserRef, b.UserRef); c != 0 {
			return c
		}
		return compareText(a.Environment, b.Environment)
	})
	shown := users[:min(len(users), SharedUsersShown)]
	return SearchResult{
		UserID: userID, Rows: rows,
		Shared:  Shared{Users: shown, UsersMore: len(users) - len(shown), UnresolvedTurns: unresolved, Partial: partial},
		Pending: pending,
	}
}

// PendingErasure is one pending erasure of the project's list.
type PendingErasure struct {
	UserID      string
	RequestedBy *string
	RequestedAt time.Time
	EraseAt     time.Time
}

// requesterName is the name of the member, or the email when the name is empty; nil when the member no longer exists.
func requesterName(name, email *string) *string {
	if name != nil && strings.TrimSpace(*name) != "" {
		n := strings.TrimSpace(*name)
		return &n
	}
	return email
}

// Result is the answer of the erase and cancel operations.
type Result struct {
	UserID       string
	Status       string
	Environments int
	// EraseAt is the time of the physical erase; nil once cancelled.
	EraseAt *time.Time
}
