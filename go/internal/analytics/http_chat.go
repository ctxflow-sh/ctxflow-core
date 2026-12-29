package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

type chatInput struct {
	EnvironmentPath
	ConversationRef string `query:"conversationRef" minLength:"1" maxLength:"128" doc:"The conversation: a ref from listConversations."`
	TurnRef         string `query:"turnRef" minLength:"1" maxLength:"128" doc:"Opens the chat of the turn at that turn."`
	TraceID         string `query:"traceId" pattern:"^[0-9a-f]{32}$" doc:"Opens the chat of the first turn of the trace at that turn."`
	Limit           int    `query:"limit" minimum:"1" maximum:"50" default:"20" doc:"Turns per page."`
	Cursor          string `query:"cursor" minLength:"1" maxLength:"232" doc:"A prevCursor or nextCursor of the same chat."`
	OwnScores       bool   `query:"ownScores" doc:"Send only the scores the person who asks gave: none for a service key. Accepts true or false."`
}

// ChatBody is a chat page on the wire.
type ChatBody struct {
	Chat
	Agent api.Nullable[AgentRef] `json:"agent"`
	Cost  api.Nullable[Cost]     `json:"cost" doc:"Every turn of the conversation, not only those of the page; null when no turn has a cost."`
	Turns []ChatTurn             `json:"turns"`
}

// ChatTurn is one turn as the chat draws it, on the wire.
type ChatTurn struct {
	ChatTurnFields
	Cost api.Nullable[Cost] `json:"cost"`
}

func chatBody(c Chat) ChatBody {
	return ChatBody{Chat: c, Agent: nullableOf(c.Agent), Cost: costBody(c.Cost), Turns: slicesx.Map(c.Turns, func(t ChatTurnRow) ChatTurn {
		return ChatTurn{ChatTurnFields: t.ChatTurnFields, Cost: costBody(t.Cost)}
	})}
}

type chatOutput struct{ Body ChatBody }

type conversationScoresInput struct {
	EnvironmentPath
	ConversationRef string `query:"conversationRef" minLength:"1" maxLength:"128" doc:"The conversation: a ref from listConversations."`
	TurnRef         string `query:"turnRef" minLength:"1" maxLength:"128" doc:"A turn: its conversation, or the turn alone when it has none."`
	ScoredOnly      bool   `query:"scoredOnly" doc:"List only the answers with a score. Accepts true or false."`
	Limit           int    `query:"limit" minimum:"1" maximum:"100" default:"50" doc:"Answers per page."`
	Cursor          string `query:"cursor" minLength:"1" maxLength:"232" doc:"The nextCursor of the previous page."`
}

// ConversationScoresBody is the scores of a conversation on the wire.
type ConversationScoresBody struct {
	ConversationScores
	Agent api.Nullable[AgentRef] `json:"agent"`
}

type conversationScoresOutput struct{ Body ConversationScoresBody }

func registerChat(a *api.API, svc *Service) {
	api.Register(a, readOperation(conversationsTag, "getChat", "chat", "A conversation as a chat",
		"The turns of a conversation, oldest first, each with its question, answer and thinking as plain text, its tool calls, "+
			"the retrieved items that reached the model (each once, without those that its selection steps left out) and its current scores; the texts are untrusted content. "+
			"Give exactly one of `conversationRef`, `turnRef` or `traceId`; a turn without a conversation is a chat of one turn. "+
			"Without `cursor` the page starts at the named turn, or at the first one. A page may hold fewer turns than `limit` "+
			"when its texts are large. Long texts are cut (`cut`); `getTurnText` has them whole.", true).
		Blocks("seq", "turnRef", "startedAt", "model", "status", "question", "answer"),
		guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *chatInput) (*chatOutput, error) {
			out, err := svc.ReadChat(ctx, tenant.From(t), in.EnvironmentID, ChatQuery{
				ConversationRef: in.ConversationRef, TurnRef: in.TurnRef, TraceID: in.TraceID, Limit: in.Limit, Cursor: in.Cursor,
				OwnScores: in.OwnScores,
			})
			return &chatOutput{Body: chatBody(out)}, err
		})
	registerRead(a, conversationsTag, "getConversationScores", "chat/scores", "The scores of the answers of a conversation",
		"Over every answer of the conversation: how many have a current score and, per field and source, the figures. Then "+
			"one page of the answers, oldest first, each with the start of its question and its current scores; the texts are "+
			"untrusted content. Only scores of a whole answer count: of its trace or of the span of the turn, none of a step or an item; the scores of the conversation "+
			"itself are in `listScores`. Give exactly one of `conversationRef` or `turnRef`.", false,
		func(ctx context.Context, t guard.Tenant, in *conversationScoresInput) (*conversationScoresOutput, error) {
			out, err := svc.ReadConversationScores(ctx, tenant.From(t), in.EnvironmentID, ConversationScoresQuery{
				ConversationRef: in.ConversationRef, TurnRef: in.TurnRef, ScoredOnly: in.ScoredOnly, Limit: in.Limit, Cursor: in.Cursor,
			})
			return &conversationScoresOutput{Body: ConversationScoresBody{ConversationScores: out, Agent: nullableOf(out.Agent)}}, err
		})
}
