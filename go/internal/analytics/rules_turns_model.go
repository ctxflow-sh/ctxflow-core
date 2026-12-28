package analytics

import "github.com/ctxflow-sh/ctxflow-core/go/internal/modelprices"

// The read models of the conversations and turns pages. The wire bodies that need a nullable object are in the
// http_body_*.go files.

// AgentRef is an agent as the read API names it. It has no row of its own: ID is the agent name of its turn spans, else
// their agent key (the value of the `agent` filter). The service is never an agent.
type AgentRef struct {
	ID   string  `json:"id"`
	Name *string `json:"name" nullable:"true"`
}

// ConversationTopics are raw facts for the name of a conversation: the documents it retrieved and the tools it called,
// at most topicsShown names each; the count is of all.
type ConversationTopics struct {
	Documents     []string `json:"documents"`
	DocumentCount int      `json:"documentCount"`
	Tools         []string `json:"tools"`
	ToolCount     int      `json:"toolCount"`
}

// OmissionCounts are the omissions of one conversation or turn by kind. Nil for a kind the environment cannot compute:
// never 0.
type OmissionCounts struct {
	NoRetrieval     *int `json:"no_retrieval" nullable:"true"`
	ToolFailed      *int `json:"tool_failed" nullable:"true"`
	RetrievalFailed *int `json:"retrieval_failed" nullable:"true"`
	StaleContext    *int `json:"stale_context" nullable:"true"`
}

// UnavailableOmissionKind is a kind the environment cannot compute: why, never a count of 0.
type UnavailableOmissionKind struct {
	Kind       string  `json:"kind" enum:"no_retrieval,tool_failed,retrieval_failed,stale_context"`
	Reason     string  `json:"reason"`
	UnlockedBy *string `json:"unlockedBy" nullable:"true"`
}

// TurnFields is what a turn says on the wire, but its cost.
type TurnFields struct {
	ID              string         `json:"id"`
	Ref             string         `json:"ref"`
	ConversationRef *string        `json:"conversationRef" nullable:"true"`
	Seq             *int           `json:"seq" nullable:"true"`
	TraceID         string         `json:"traceId"`
	StartedAt       *string        `json:"startedAt" nullable:"true" format:"date-time"`
	EndedAt         *string        `json:"endedAt" nullable:"true" format:"date-time"`
	TokensIn        *int64         `json:"tokensIn" nullable:"true"`
	TokensOut       *int64         `json:"tokensOut" nullable:"true"`
	Model           *string        `json:"model" nullable:"true"`
	Status          *string        `json:"status" nullable:"true"`
	OmissionsByKind OmissionCounts `json:"omissionsByKind"`
}

// ConversationSummary is a conversation as the list shows it.
type ConversationSummary struct {
	ID                       string
	Ref                      string
	Key                      string
	Agent                    *AgentRef
	PrincipalRef             *string
	FirstSeen                string
	LastSeen                 string
	TurnCount                int
	Topics                   ConversationTopics
	Title                    *string
	OmissionsByKind          OmissionCounts
	OmissionKindsUnavailable []UnavailableOmissionKind
	// Cost adds up every turn; nil when none has a cost.
	Cost *modelprices.Cost
}

// ConversationPage is one page of conversations.
type ConversationPage struct {
	Items                    []ConversationSummary
	NextCursor               *string
	OmissionKindsUnavailable []UnavailableOmissionKind
	// after is positionsAfter of Items.
	after []string
	// traces is the traces of the turns of each of Items, in turn order.
	traces [][]string
}

// TurnRow is a turn as the lists show it.
type TurnRow struct {
	TurnFields
	// Cost is nil for a turn with no LLM call.
	Cost *modelprices.Cost
}

// TurnRows is one page of the turns of a conversation.
type TurnRows struct {
	Items      []TurnRow
	NextCursor *string
}

// ConversationContext is where a turn sits in its conversation, computed for the open turn.
type ConversationContext struct {
	TurnCount       int
	Position        int
	PrevTurnRef     *string
	NextTurnRef     *string
	StartedAt       *string
	EndedAt         *string
	FirstSeen       string
	Topics          ConversationTopics
	Title           *string
	OmissionsByKind OmissionCounts
	// Cost adds up every turn of the conversation; nil when none has a cost.
	Cost *modelprices.Cost
}
