package evals

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// QueueConversationBody is the turns of a queue that belong to one conversation.
type QueueConversationBody struct {
	// ID names it in the routes of the queue: the ref of the conversation, or the trace id of a turn without one.
	ID              string  `json:"id"`
	ConversationRef *string `json:"conversationRef" nullable:"true"`
	// Question is the start of the question of its first turn in the queue; null when there is no live text.
	Question *string `json:"question" nullable:"true"`
	Pending  int     `json:"pending"`
	Done     int     `json:"done"`
	Skipped  int     `json:"skipped"`
	// HeldBy is who has a reservation on its turns, another person before the caller; null when nobody has.
	HeldBy *string `json:"heldBy" nullable:"true"`
	// Turns are the turns in the queue, in the order of the conversation.
	Turns []QueueItemBody `json:"turns" nullable:"false"`
}

func toConversationBody(environmentID string, q QueueConversation) QueueConversationBody {
	return QueueConversationBody{
		ID: q.ID, ConversationRef: q.Ref, Question: q.Question, Pending: q.Pending, Done: q.Done, Skipped: q.Skipped, HeldBy: q.HeldBy,
		Turns: slicesx.Map(q.Turns, func(v ItemView) QueueItemBody { return toItemBody(environmentID, v) }),
	}
}

type (
	conversationsInput struct {
		QueuePath
		Cursor string `query:"cursor" minLength:"1" maxLength:"512" doc:"The nextCursor of the previous page."`
		Limit  int    `query:"limit" default:"50" minimum:"1" maximum:"100" doc:"Conversations per page."`
	}
	conversationPath struct {
		QueuePath
		ConversationID string `path:"conversationId" minLength:"1" doc:"The conversation: an id from listAnnotationQueueConversations."`
	}
	conversationsOutput struct {
		Body struct {
			Items      []QueueConversationBody `json:"items" nullable:"false"`
			NextCursor *string                 `json:"nextCursor" nullable:"true"`
			// Total and Done count the conversations of the queue; done ones have no pending turn.
			Total int64 `json:"total"`
			Done  int64 `json:"done"`
		}
	}
	conversationOutput struct{ Body QueueConversationBody }
	takenOutput        struct {
		Body struct {
			// Reserved is false when another person holds a turn of it (see heldBy) or none is left for the caller.
			Reserved     bool                  `json:"reserved"`
			Conversation QueueConversationBody `json:"conversation"`
		}
	}
)

const conversationRoute = queueRoute + "/conversations/{conversationId}"

func registerQueueConversations(a *api.API, s *QueueService) {
	api.Register(a, queueOperation("listAnnotationQueueConversations", http.MethodGet, queueRoute+"/conversations",
		"Conversations of a queue", "The turns of the queue by conversation, in the order they were first added, paged with a cursor."),
		guard.Can("score", "read"), func(ctx context.Context, t guard.Tenant, in *conversationsInput) (*conversationsOutput, error) {
			page, err := s.Conversations(ctx, tenant.From(t), in.ref(), in.Cursor, in.Limit)
			if err != nil {
				return nil, err
			}
			out := &conversationsOutput{}
			out.Body.Items = slicesx.Map(page.Items, func(q QueueConversation) QueueConversationBody {
				return toConversationBody(in.EnvironmentID, q)
			})
			out.Body.NextCursor, out.Body.Total, out.Body.Done = page.NextCursor, page.Total, page.Done
			return out, nil
		})
	api.Register(a, queueOperation("takeAnnotationQueueConversation", http.MethodPost, conversationRoute+"/take",
		"Reserve a conversation of a queue", "Reserves for 10 minutes all its free pending turns, or none when another person "+
			"holds one. The caller's reservations on other conversations of the queue end. 403 `FORBIDDEN` for a service "+
			"key. 409 `CONFLICT` for an archived queue.", apierr.Forbidden, apierr.Conflict),
		guard.Can("score", "annotate"), func(ctx context.Context, t guard.Tenant, in *conversationPath) (*takenOutput, error) {
			taken, err := s.Take(ctx, tenant.From(t), in.ref(), in.ConversationID)
			if err != nil {
				return nil, err
			}
			out := &takenOutput{}
			out.Body.Reserved = taken.Reserved
			out.Body.Conversation = toConversationBody(in.EnvironmentID, taken.Conversation)
			return out, nil
		})
	for _, move := range []struct{ id, name, summary, description string }{
		{
			"completeAnnotationQueueConversation", MoveComplete, "Finish a conversation",
			"Closes the turns the caller holds: done with a score of theirs on the trace, else skipped.",
		},
		{"skipAnnotationQueueConversation", MoveSkip, "Skip a conversation", "Closes the turns the caller holds as skipped."},
		{"releaseAnnotationQueueConversation", MoveRelease, "Release a conversation", "Gives the turns the caller holds back to the queue."},
		{
			"renewAnnotationQueueConversation", MoveRenew, "Extend the reservation of a conversation",
			"The reservations the caller holds in it end 10 minutes from now.",
		},
	} {
		api.Register(a, queueOperation(move.id, http.MethodPost, conversationRoute+"/"+move.name, move.summary,
			move.description+reservationErrors, apierr.Forbidden, apierr.Conflict),
			guard.Can("score", "annotate"), func(ctx context.Context, t guard.Tenant, in *conversationPath) (*conversationOutput, error) {
				q, err := s.MoveConversation(ctx, tenant.From(t), in.ref(), in.ConversationID, move.name)
				if err != nil {
					return nil, err
				}
				return &conversationOutput{Body: toConversationBody(in.EnvironmentID, q)}, nil
			})
	}
}
