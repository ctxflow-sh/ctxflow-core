package analytics

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/modelprices"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
)

// The read model of the chat of a conversation.

// ChatText is a text of the chat: the text of a turn, cut to a length a list can hold.
type ChatText struct {
	TextValue
	// Cut is true when the chat left out the end of the text; the text of the turn has it whole.
	Cut bool `json:"cut"`
	// Cleaned is true when a question, an answer or a thinking was taken out of a longer stored value; the text of the
	// turn, asked as stored, has that value.
	Cleaned bool `json:"cleaned"`
}

// ChatToolCall is one tool call of a turn.
type ChatToolCall struct {
	ToolCallID string `json:"toolCallId"`
	// SpanRef names the span of the call in the trace explorer.
	SpanRef string `json:"spanRef"`
	// ReceivedAt is when the span arrived: the windows of the views are of arrival.
	ReceivedAt string `json:"receivedAt" format:"date-time"`
	Name       string `json:"name"`
	// InTools is true when the call counts as a tool call in the per-tool view.
	InTools bool     `json:"inTools"`
	Status  *string  `json:"status" nullable:"true"`
	Input   ChatText `json:"input"`
	Output  ChatText `json:"output"`
	Error   ChatText `json:"error"`
}

// ChatChunk is one retrieved item that reached the model.
type ChatChunk struct {
	// ToolCallID and Rank name the item in the text of the turn: the call of the turn that stored its text.
	ToolCallID string `json:"toolCallId"`
	Rank       int    `json:"rank"`
	// Position is the place of the item among the CallItems that call passed on, from 1.
	Position  int `json:"position" doc:"Place of the item among the callItems of its call, from 1."`
	CallItems int `json:"callItems" doc:"How many items the call toolCallId passed on."`
	// SpanRef names the span of that call in the trace explorer and in the provenance of the item.
	SpanRef string `json:"spanRef"`
	// ReceivedAt is when that span arrived.
	ReceivedAt string `json:"receivedAt" format:"date-time"`
	// Kind is chunk, record or resource; ItemRef is the id the item is stored by.
	Kind    string `json:"kind"`
	ItemRef string `json:"itemRef"`
	// SourceID and DataSource are what the application declared; null when it declared none.
	SourceID   *string  `json:"sourceId" nullable:"true"`
	DataSource *string  `json:"dataSource" nullable:"true"`
	SourceName string   `json:"sourceName"`
	Score      *float64 `json:"score" nullable:"true"`
	Text       ChatText `json:"text"`
}

// ChatTurnFields is what one turn of the chat says on the wire, but its cost.
type ChatTurnFields struct {
	TurnRef   string   `json:"turnRef"`
	TraceID   string   `json:"traceId"`
	TraceRef  string   `json:"traceRef"`
	Seq       int      `json:"seq"`
	StartedAt *string  `json:"startedAt" nullable:"true" format:"date-time"`
	EndedAt   *string  `json:"endedAt" nullable:"true" format:"date-time"`
	Status    *string  `json:"status" nullable:"true"`
	Model     *string  `json:"model" nullable:"true"`
	Question  ChatText `json:"question"`
	Answer    ChatText `json:"answer"`
	// Thinking is not_received unless the messages of the model held reasoning.
	Thinking           ChatText       `json:"thinking"`
	ToolCalls          []ChatToolCall `json:"toolCalls"`
	ToolCallsTruncated bool           `json:"toolCallsTruncated"`
	Chunks             []ChatChunk    `json:"chunks"`
	ChunksTruncated    bool           `json:"chunksTruncated"`
	// Scores are the current scores of the trace of the turn, newest first, as `getTurn` gives them.
	Scores          []scoring.ScoreBody `json:"scores" nullable:"false"`
	ScoresTruncated bool                `json:"scoresTruncated"`
}

// ChatTurnRow is one turn as the chat draws it.
type ChatTurnRow struct {
	ChatTurnFields
	// Cost is nil for a turn with no LLM call.
	Cost *modelprices.Cost
}

// Chat is one page of a conversation as a chat, oldest turn first.
type Chat struct {
	// ConversationRef is null for a turn that has no conversation: a chat of one turn.
	ConversationRef *string `json:"conversationRef" nullable:"true"`
	Title           *string `json:"title" nullable:"true"`
	// Agent is put on the wire by the transport, which declares it nullable.
	Agent *AgentRef `json:"-"`
	// Cost adds up every turn of the chat, not only those of the page; nil when none has a cost. The transport puts it on
	// the wire.
	Cost          *modelprices.Cost `json:"-"`
	PrincipalRef  *string           `json:"principalRef" nullable:"true"`
	TurnCount     int               `json:"turnCount"`
	StoreText     bool              `json:"storeText"`
	RetentionDays int               `json:"retentionDays"`
	// Turns are put on the wire by the transport, with their costs.
	Turns      []ChatTurnRow `json:"-"`
	PrevCursor *string       `json:"prevCursor" nullable:"true" minLength:"1"`
	NextCursor *string       `json:"nextCursor" nullable:"true" minLength:"1"`
}

// ChatQuery names the chat and the page: exactly one of ConversationRef, TurnRef and TraceID.
type ChatQuery struct {
	ConversationRef string
	TurnRef         string
	TraceID         string
	Limit           int
	Cursor          string
	// OwnScores leaves out every score but those of the person who asks.
	OwnScores bool
}
