package analytics

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

const (
	conversationsTag = "Conversations"
	turnsTag         = "Turns"
)

type conversationsInput struct {
	EnvironmentPath
	RangeQuery
	Agent    string `query:"agent" minLength:"1" maxLength:"1024"`
	User     string `query:"user" minLength:"1" maxLength:"256"`
	DateMode string `query:"dateMode" enum:"started,active" default:"started" doc:"started (default): first_seen in [from, to). active: the conversation overlaps it."`
	Document string `query:"document" minLength:"1" maxLength:"4096" doc:"The source_id of a document: conversations that retrieved a chunk of it."`
	Kind     string `query:"kind" enum:"no_retrieval,tool_failed,retrieval_failed,stale_context"`
	PageQuery
}

type issueCountsInput struct {
	EnvironmentPath
	RangeQuery
	Agent    string `query:"agent" minLength:"1" maxLength:"1024"`
	User     string `query:"user" minLength:"1" maxLength:"256"`
	DateMode string `query:"dateMode" enum:"started,active" default:"started"`
	Document string `query:"document" minLength:"1" maxLength:"4096"`
}

type issueCountsOutput struct{ Body IssueCounts }

type conversationsOutput struct{ Body ConversationPageBody }

type conversationTurnsInput struct {
	EnvironmentPath
	ConversationRef string `path:"conversationRef" minLength:"1" maxLength:"128"`
	PageQuery
}

type conversationTurnsOutput struct{ Body TurnPage }

// TurnPath is the path of a turn of an environment.
type TurnPath struct {
	EnvironmentPath
	TurnRef string `path:"turnRef" minLength:"1" maxLength:"128"`
}

type turnNeighboursInput struct {
	TurnPath
	Radius int `query:"radius" minimum:"1" maximum:"20" default:"10"`
}

type turnNeighboursOutput struct{ Body []TurnSummary }

type turnDetailOutput struct{ Body TurnDetailBody }

type turnTextOutput struct{ Body TurnText }

// registerTurns declares the conversation and turn reads.
func registerTurns(a *api.API, svc *Service) {
	read := func(id, path, tag, summary, description string, mcp bool) api.Operation {
		return api.Operation{
			ID: id, Method: http.MethodGet, Path: "/environments/{environmentId}/" + path, Tags: []string{tag},
			Summary: summary, Description: description,
			Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: mcp},
			Errors: []apierr.Code{apierr.Validation, apierr.NotFound},
		}
	}
	api.Register(a, read("listConversations", "conversations", conversationsTag, "Conversations of an environment",
		"Newest first (keyset on first_seen, id), filtered by `agent`, `user` (the user id as received), `document`, `kind` and `from` (inclusive) / `to` (exclusive). "+
			"`dateMode` picks whether the range bounds first_seen (`started`, default) or overlaps the activity (`active`).", true),
		guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *conversationsInput) (*conversationsOutput, error) {
			if err := in.checkOrder(); err != nil {
				return nil, err
			}
			out, err := svc.ListConversations(ctx, ctxOf(t), in.EnvironmentID, ConversationQuery{
				From: in.From, To: in.To, Agent: in.Agent, User: in.User, Document: in.Document, Active: in.DateMode == "active",
				Kind: in.Kind, Limit: in.Limit, Cursor: in.Cursor,
			})
			return &conversationsOutput{Body: conversationPageBody(out)}, err
		})
	api.Register(a, read("getConversationIssueCounts", "conversations/issue-counts", conversationsTag,
		"Omission counts of the conversations a filter matches",
		"How many of the conversations that match the list filters (`agent`, `user`, `document`, `from`, `to`, `dateMode`; no page, no `kind`) "+
			"have at least one omission of each kind, and how many match in all. A kind the environment cannot compute is null, never 0.", false),
		guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *issueCountsInput) (*issueCountsOutput, error) {
			if err := in.checkOrder(); err != nil {
				return nil, err
			}
			out, err := svc.ConversationIssueCounts(ctx, ctxOf(t), in.EnvironmentID, ConversationQuery{
				From: in.From, To: in.To, Agent: in.Agent, User: in.User, Document: in.Document, Active: in.DateMode == "active",
			})
			return &issueCountsOutput{Body: out}, err
		})
	api.Register(a, read("listConversationTurns", "conversations/{conversationRef}/turns", conversationsTag, "Turns of a conversation",
		"In time order. The cursor is the ref of the last turn of the previous page.", true),
		guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *conversationTurnsInput) (*conversationTurnsOutput, error) {
			out, err := svc.ListConversationTurns(ctx, ctxOf(t), in.EnvironmentID, in.ConversationRef, in.Limit, in.Cursor)
			return &conversationTurnsOutput{Body: out}, err
		})
	api.Register(a, read("getTurn", "turns/{turnRef}", turnsTag, "One turn with its tool calls and retrieved items", "", true),
		guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *TurnPath) (*turnDetailOutput, error) {
			out, err := svc.ReadTurn(ctx, ctxOf(t), in.EnvironmentID, in.TurnRef)
			return &turnDetailOutput{Body: turnDetailBody(out)}, err
		})
	api.Register(a, read("getTurnText", "turns/{turnRef}/text", turnsTag, "The text of one turn",
		"Prompt, answer, tool calls and retrieved items, each with a state, so a missing text always says why.", true),
		guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *TurnPath) (*turnTextOutput, error) {
			out, err := svc.ReadTurnText(ctx, ctxOf(t), in.EnvironmentID, in.TurnRef)
			return &turnTextOutput{Body: out}, err
		})
	api.Register(a, read("getTurnNeighbours", "turns/{turnRef}/neighbours", turnsTag, "The turns around one turn of its conversation",
		"Up to `radius` turns on each side, for the turn tabs.", false),
		guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *turnNeighboursInput) (*turnNeighboursOutput, error) {
			out, err := svc.TurnNeighbours(ctx, ctxOf(t), in.EnvironmentID, in.TurnRef, in.Radius)
			return &turnNeighboursOutput{Body: out}, err
		})
}
