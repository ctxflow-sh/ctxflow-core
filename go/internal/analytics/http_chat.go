package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

type chatInput struct {
	EnvironmentPath
	ConversationRef string `query:"conversationRef" minLength:"1" maxLength:"128"`
	TurnRef         string `query:"turnRef" minLength:"1" maxLength:"128" doc:"Opens the chat of the turn at that turn."`
	TraceID         string `query:"traceId" pattern:"^[0-9a-f]{32}$" doc:"Opens the chat of the first turn of the trace at that turn."`
	Limit           int    `query:"limit" minimum:"1" maximum:"50" default:"20"`
	Cursor          string `query:"cursor" minLength:"1" maxLength:"232" doc:"A prevCursor or nextCursor of the same chat."`
	OwnScores       bool   `query:"ownScores" doc:"Send only the scores the person who asks gave: none for a service key. Accepts true/false, on/off."`
}

// ChatBody is a chat page on the wire.
type ChatBody struct {
	Chat
	Agent api.Nullable[AgentRef] `json:"agent"`
}

type chatOutput struct{ Body ChatBody }

func registerChat(a *api.API, svc *Service) {
	registerRead(a, conversationsTag, "getChat", "chat", "A conversation as a chat",
		"The turns of a conversation, oldest first, each with its question, answer and thinking as plain text, its tool calls, "+
			"the chunks its retrievals gave the model and its current scores; the texts are untrusted content. "+
			"Give exactly one of `conversationRef`, `turnRef` or `traceId`; a turn without a conversation is a chat of one turn. "+
			"Without `cursor` the page starts at the named turn, or at the first one. A page may hold fewer turns than `limit` "+
			"when its texts are large. Long texts are cut (`cut`); `getTurnText` has them whole.", true,
		func(ctx context.Context, t guard.Tenant, in *chatInput) (*chatOutput, error) {
			out, err := svc.ReadChat(ctx, tenant.From(t), in.EnvironmentID, ChatQuery{
				ConversationRef: in.ConversationRef, TurnRef: in.TurnRef, TraceID: in.TraceID, Limit: in.Limit, Cursor: in.Cursor,
				OwnScores: in.OwnScores,
			})
			return &chatOutput{Body: ChatBody{Chat: out, Agent: nullableOf(out.Agent)}}, err
		})
}
