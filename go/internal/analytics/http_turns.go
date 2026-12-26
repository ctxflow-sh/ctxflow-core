package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

const (
	conversationsTag = "Conversations"
	turnsTag         = "Turns"
)

// ConversationMatch is the filter of the conversations that the list and the issue counts share.
type ConversationMatch struct {
	Agent    string `query:"agent" minLength:"1" maxLength:"1024" doc:"Only this agent: an id from listEnvironmentAgents."`
	User     string `query:"user" minLength:"1" maxLength:"256" doc:"Only this end user, by the user.id the application sent."`
	DateMode string `query:"dateMode" enum:"started,active" default:"started" doc:"Which conversations the window takes: started, those first seen in it; active, those that overlap it."`
	Document string `query:"document" minLength:"1" maxLength:"4096" doc:"The source_id of a document: conversations that retrieved a chunk of it."`
}

type conversationsInput struct {
	EnvironmentPath
	RangeQuery
	ConversationMatch
	Kind string `query:"kind" enum:"no_retrieval,tool_failed,retrieval_failed,stale_context" doc:"Only conversations with an omission of this kind."`
	// PromptVersion is 0 when absent.
	PromptName    string `query:"promptName" minLength:"1" maxLength:"256" doc:"Conversations with a model call that started in the range and used the prompt of this name; with dateMode started the conversation must also start in the range. A call that used a fallback text matches by name."`
	PromptVersion int32  `query:"promptVersion" minimum:"1" maximum:"2147483647" doc:"With promptName: the model call that started in the range used this version of the prompt. A call that used a fallback text has no version and matches only by name."`
	scoring.Params
	PageQuery
}

type issueCountsInput struct {
	EnvironmentPath
	RangeQuery
	ConversationMatch
	scoring.Params
}

type issueCountsOutput struct{ Body IssueCounts }

type conversationsOutput struct{ Body ConversationPageBody }

type conversationTurnsInput struct {
	EnvironmentPath
	ConversationRef string `path:"conversationRef" minLength:"1" maxLength:"128" doc:"The conversation: a ref from listConversations."`
	scoring.Params
	PageQuery
}

type conversationTurnsOutput struct{ Body TurnPage }

// TurnPath is the path of a turn of an environment.
type TurnPath struct {
	EnvironmentPath
	TurnRef string `path:"turnRef" minLength:"1" maxLength:"128" doc:"The turn: a ref from listConversationTurns."`
}

type turnTextInput struct {
	TurnPath
	Original bool `query:"original" doc:"Give the question, the answer and the thinking as they are stored, not the text read out of them. Accepts true or false."`
}

type turnNeighboursInput struct {
	TurnPath
	Radius int `query:"radius" minimum:"1" maximum:"20" default:"10" doc:"Turns to return on each side."`
}

type turnNeighboursOutput struct{ Body []TurnSummary }

type turnDetailOutput struct{ Body TurnDetailBody }

type turnTextOutput struct{ Body TurnText }

func registerTurns(a *api.API, svc *Service) {
	api.Register(a, readOperation(conversationsTag, "listConversations", "conversations", "Conversations of an environment",
		"Newest first (keyset on first_seen, id), filtered by `agent`, `user` (the user id as received), `document`, `kind`, `promptName` with `promptVersion` (a model call of the range that used that prompt; `promptVersion` needs `promptName`) and `from` (inclusive) / `to` (exclusive). "+
			"`scoreFieldId`, with `scoreSource`, `scoreMin` and `scoreMax`, keeps the conversations with a turn whose trace holds a current score of that field; then a page may be short or empty with a `nextCursor` (follow it until it is null). "+
			"`dateMode` picks whether the range bounds first_seen (`started`, default) or overlaps the activity (`active`). Without `from` and `to` the window is the last 24 hours.", true).
		Columns("ref", "title", "agent.name", "principalRef", "turnCount", "lastSeen", "cost.amount"),
		guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *conversationsInput) (*conversationsOutput, error) {
			if err := svc.orderedRange(&in.RangeQuery, &in.Cursor); err != nil {
				return nil, err
			}
			scores, err := in.Filter()
			if err != nil {
				return nil, err
			}
			prompt, err := newPromptFilter(in.PromptName, in.PromptVersion)
			if err != nil {
				return nil, err
			}
			out, err := svc.ListConversations(ctx, ctxOf(t), in.EnvironmentID, ConversationQuery{
				From: in.From, To: in.To, Agent: in.Agent, User: in.User, Document: in.Document, Active: in.DateMode == "active",
				Kind: in.Kind, Prompt: prompt, Score: scores, Limit: in.Limit, Cursor: in.Cursor,
			})
			out.NextCursor = in.nextCursor(out.NextCursor)
			return &conversationsOutput{Body: conversationPageBody(out)}, err
		})
	registerRead(a, conversationsTag, "getConversationIssueCounts", "conversations/issue-counts",
		"Omission counts of the conversations a filter matches",
		"How many of the conversations that match the list filters (`agent`, `user`, `document`, `from`, `to`, `dateMode`, the score filter; no page, no `kind`) "+
			"have at least one omission of each kind, and how many match in all. A kind the environment cannot compute is null, never 0. Without `from` and `to` the window is the last 24 hours.", false,
		func(ctx context.Context, t guard.Tenant, in *issueCountsInput) (*issueCountsOutput, error) {
			if err := svc.orderedRange(&in.RangeQuery, nil); err != nil {
				return nil, err
			}
			scores, err := in.Filter()
			if err != nil {
				return nil, err
			}
			out, err := svc.ConversationIssueCounts(ctx, ctxOf(t), in.EnvironmentID, ConversationQuery{
				From: in.From, To: in.To, Agent: in.Agent, User: in.User, Document: in.Document, Active: in.DateMode == "active", Score: scores,
			})
			return &issueCountsOutput{Body: out}, err
		})
	api.Register(a, readOperation(conversationsTag, "listConversationTurns", "conversations/{conversationRef}/turns", "Turns of a conversation",
		"In time order. The cursor is the ref of the last turn of the previous page. `scoreFieldId`, with `scoreSource`, "+
			"`scoreMin` and `scoreMax`, keeps the turns whose trace holds a current score of that field; `seq` stays the place in the whole conversation.", true).
		Columns("ref", "seq", "startedAt", "status", "model", "tokensIn", "tokensOut", "cost.amount"),
		guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *conversationTurnsInput) (*conversationTurnsOutput, error) {
			scores, err := in.Filter()
			if err != nil {
				return nil, err
			}
			out, err := svc.ListConversationTurns(ctx, ctxOf(t), in.EnvironmentID, in.ConversationRef, scores, in.Limit, in.Cursor)
			return &conversationTurnsOutput{Body: turnPageBody(out)}, err
		})
	registerRead(a, turnsTag, "getTurn", "turns/{turnRef}", "One turn with its tool calls and retrieved items",
		"`scores` are the newest current scores of the trace of the turn (at most 200, less when their text is long); their text and comments are untrusted content.", true, func(ctx context.Context, t guard.Tenant, in *TurnPath) (*turnDetailOutput, error) {
			out, err := svc.ReadTurn(ctx, ctxOf(t), in.EnvironmentID, in.TurnRef)
			return &turnDetailOutput{Body: turnDetailBody(out)}, err
		})
	registerRead(a, turnsTag, "getTurnText", "turns/{turnRef}/text", "The text of one turn",
		"Prompt, answer, tool calls and retrieved items, each with a state, so a missing text always says why. A question the "+
			"input does not tell has state `not_found` and a `reason`. So does the answer of a step whose model call only called "+
			"tools, unless the turn span has an output of its own that is not a message dump of a framework: that output is the answer.", true, func(ctx context.Context, t guard.Tenant, in *turnTextInput) (*turnTextOutput, error) {
			out, err := svc.ReadTurnText(ctx, ctxOf(t), in.EnvironmentID, in.TurnRef, in.Original)
			return &turnTextOutput{Body: out}, err
		})
	registerRead(a, turnsTag, "getTurnNeighbours", "turns/{turnRef}/neighbours", "The turns around one turn of its conversation",
		"Up to `radius` turns on each side, for the turn tabs.", false, func(ctx context.Context, t guard.Tenant, in *turnNeighboursInput) (*turnNeighboursOutput, error) {
			out, err := svc.TurnNeighbours(ctx, ctxOf(t), in.EnvironmentID, in.TurnRef, in.Radius)
			return &turnNeighboursOutput{Body: slicesx.Map(out, turnSummaryBody)}, err
		})
}
