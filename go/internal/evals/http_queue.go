package evals

import (
	"context"
	"net/http"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// QueueCountsBody is the items of a queue by status.
type QueueCountsBody struct {
	Pending int64 `json:"pending"`
	Done    int64 `json:"done"`
	Skipped int64 `json:"skipped"`
}

// QueueBody is an annotation queue.
type QueueBody struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Fields are the fields the queue asks for now, in its order: an archived field is left out.
	Fields    []FieldBody     `json:"fields" nullable:"false"`
	Counts    QueueCountsBody `json:"counts"`
	CreatedAt string          `json:"createdAt" format:"date-time"`
	// ArchivedAt is when the queue was archived; null for a queue in work.
	ArchivedAt *string `json:"archivedAt" format:"date-time" nullable:"true"`
}

func toQueueBody(v QueueView) QueueBody {
	return QueueBody{
		ID: v.Queue.ID, Name: v.Queue.Name, Fields: slicesx.Map(v.Fields, toFieldBody),
		Counts:    QueueCountsBody{Pending: v.Pending, Done: v.Done, Skipped: v.Skipped},
		CreatedAt: wire.ISO(v.Queue.CreatedAt), ArchivedAt: wire.ISOPtr(v.Queue.ArchivedAt),
	}
}

// QueueItemBody is a turn in a queue.
type QueueItemBody struct {
	ID      string `json:"id"`
	TraceID string `json:"traceId"`
	// TraceRef opens the trace with getTrace.
	TraceRef string `json:"traceRef"`
	Status   string `json:"status" enum:"pending,done,skipped"`
	// AssignedTo is the user the item is kept for; null for anyone.
	AssignedTo *string `json:"assignedTo" nullable:"true"`
	// ClaimedBy and ClaimedUntil are the reservation in force; null when there is none.
	ClaimedBy    *string `json:"claimedBy" nullable:"true"`
	ClaimedUntil *string `json:"claimedUntil" format:"date-time" nullable:"true"`
	// CompletedBy and CompletedAt say who completed or skipped the item, and when.
	CompletedBy *string `json:"completedBy" nullable:"true"`
	CompletedAt *string `json:"completedAt" format:"date-time" nullable:"true"`
	CreatedAt   string  `json:"createdAt" format:"date-time"`
	// OtherSources are the sources of the scores of the trace other than the ones of the person who completed the item.
	// Null until the item is done.
	OtherSources []string `json:"otherSources" enum:"api,judge,human,end_user" nullable:"true"`
}

func toItemBody(environmentID string, v ItemView) QueueItemBody {
	r := v.Item
	return QueueItemBody{
		ID: r.ID, TraceID: r.TraceID, TraceRef: wire.StableRef(environmentID, r.TraceID), Status: r.Status,
		AssignedTo: r.AssignedTo, ClaimedBy: r.ClaimedBy, ClaimedUntil: wire.ISOPtr(r.ClaimedUntil),
		CompletedBy: r.CompletedBy, CompletedAt: wire.ISOPtr(r.CompletedAt), CreatedAt: wire.ISO(r.CreatedAt),
		OtherSources: v.OtherSources,
	}
}

// TraceFilterBody is the filters of the list of traces. Without from and to the window is the last 24 hours.
type TraceFilterBody struct {
	From    string `json:"from,omitempty" format:"date-time"`
	To      string `json:"to,omitempty" format:"date-time"`
	Q       string `json:"q,omitempty" maxLength:"200"`
	Service string `json:"service,omitempty" maxLength:"200"`
	Status  string `json:"status,omitempty" enum:"unset,ok,error"`
	TraceID string `json:"traceId,omitempty" pattern:"^[0-9a-f]{32}$"`
}

func (f TraceFilterBody) query() *trace.Query {
	return &trace.Query{
		From: f.From, To: f.To, Q: f.Q, HasQ: f.Q != "", Service: f.Service, HasService: f.Service != "",
		Status: f.Status, HasStatus: f.Status != "", TraceID: f.TraceID, HasTraceID: f.TraceID != "",
	}
}

// ConversationFilterBody is the filters of the list of conversations. Without from and to the window is the last 24
// hours.
type ConversationFilterBody struct {
	From     *time.Time `json:"from,omitempty" format:"date-time"`
	To       *time.Time `json:"to,omitempty" format:"date-time"`
	Agent    string     `json:"agent,omitempty" maxLength:"1024"`
	User     string     `json:"user,omitempty" maxLength:"256"`
	Document string     `json:"document,omitempty" maxLength:"4096"`
	DateMode string     `json:"dateMode,omitempty" enum:"started,active"`
	Kind     string     `json:"kind,omitempty" enum:"no_retrieval,tool_failed,retrieval_failed,stale_context"`
}

func (f ConversationFilterBody) filter() *ConversationFilter {
	q := &ConversationFilter{Agent: f.Agent, User: f.User, Document: f.Document, Active: f.DateMode == "active", Kind: f.Kind}
	if f.From != nil {
		q.From = *f.From
	}
	if f.To != nil {
		q.To = *f.To
	}
	return q
}

// NewQueueBody is the body of the create route.
type NewQueueBody struct {
	// Name is trimmed: 1 to 80 characters.
	Name string `json:"name"`
	// FieldIDs are the score fields the queue asks for, in order: active fields that people are offered.
	FieldIDs []string `json:"fieldIds" minItems:"1" maxItems:"50" uniqueItems:"true"`
}

// TurnSelectionBody is the turns to add: exactly one of the three.
type TurnSelectionBody struct {
	TraceIDs      []string                `json:"traceIds,omitempty" minItems:"1" maxItems:"500"`
	Traces        *TraceFilterBody        `json:"traces,omitempty"`
	Conversations *ConversationFilterBody `json:"conversations,omitempty"`
	// ConversationRef adds every turn of one conversation.
	ConversationRef string `json:"conversationRef,omitempty" maxLength:"200"`
	// Cursor is the nextCursor of the previous request with the same selection; not with traceIds.
	Cursor string `json:"cursor,omitempty" maxLength:"2048"`
}

func (b TurnSelectionBody) selection() Selection {
	out := Selection{TraceIDs: b.TraceIDs, ConversationRef: b.ConversationRef, Cursor: b.Cursor}
	if b.Traces != nil {
		out.Traces = b.Traces.query()
	}
	if b.Conversations != nil {
		out.Conversations = b.Conversations.filter()
	}
	return out
}

// AddedTurnsBody is the outcome of adding turns.
type AddedTurnsBody struct {
	Added        int `json:"added"`
	AlreadyThere int `json:"alreadyThere"`
	// LeftOut are the selected turns that are not in the queue: no such trace, or no room for it.
	LeftOut int `json:"leftOut"`
	// More is true when the filter has turns after the ones of this request (at most 500) and the queue has room.
	More bool `json:"more"`
	// NextCursor goes on with them: send it as `cursor` with the same filter. Null when more is false.
	NextCursor *string `json:"nextCursor" nullable:"true"`
	// QueueFull is true when the queue has no room left and the filter was not read to its end: more turns can match
	// it than the counts say.
	QueueFull bool `json:"queueFull"`
}

type (
	queuesInput struct {
		EnvironmentPath
		IncludeArchived bool `query:"includeArchived" doc:"Also list the archived queues."`
	}
	createQueueInput struct {
		EnvironmentPath
		Body NewQueueBody
	}
	// QueuePath is the queue a route acts on.
	QueuePath struct {
		EnvironmentPath
		QueueID string `path:"queueId" minLength:"1"`
	}
	renameQueueInput struct {
		QueuePath
		Body struct {
			Name string `json:"name"`
		}
	}
	addTurnsInput struct {
		QueuePath
		Body TurnSelectionBody
	}
	itemsInput struct {
		QueuePath
		Status string `query:"status" enum:"pending,done,skipped"`
		Cursor string `query:"cursor" minLength:"1" maxLength:"512"`
		Limit  int    `query:"limit" default:"50" minimum:"1" maximum:"100"`
	}
	// ItemPath is the item a route acts on.
	ItemPath struct {
		QueuePath
		ItemID string `path:"itemId" minLength:"1"`
	}
	completeInput struct {
		ItemPath
		Body struct {
			Scores []NewScore `json:"scores" minItems:"1" maxItems:"50"`
		}
	}
	assignInput struct {
		ItemPath
		Body struct {
			// UserID is a member of the organization; null leaves the item for anyone.
			UserID *string `json:"userId" nullable:"true" maxLength:"256"`
		}
	}
	queuesOutput struct{ Body []QueueBody }
	queueOutput  struct{ Body QueueBody }
	addedOutput  struct{ Body AddedTurnsBody }
	itemsOutput  struct {
		Body struct {
			Items      []QueueItemBody `json:"items" nullable:"false"`
			NextCursor *string         `json:"nextCursor" nullable:"true"`
		}
	}
	itemOutput struct{ Body QueueItemBody }
	nextOutput struct {
		Body struct {
			// Item is null when the queue has no turn free for the caller.
			Item api.Nullable[QueueItemBody] `json:"item"`
			// Conversation is the one of item, all its free turns reserved; null when item is null.
			Conversation api.Nullable[QueueConversationBody] `json:"conversation"`
		}
	}
	completedOutput struct {
		Body struct {
			Item QueueItemBody `json:"item"`
			WrittenScoresBody
		}
	}
)

func (p QueuePath) ref() QueueRef {
	return QueueRef{ProjectID: p.ProjectID, EnvironmentID: p.EnvironmentID, QueueID: p.QueueID}
}

const (
	queuesPath = "/projects/{projectId}/environments/{environmentId}/annotation-queues"
	queueRoute = queuesPath + "/{queueId}"
	itemRoute  = queueRoute + "/items/{itemId}"
)

func queueOperation(id, method, path, summary, description string, errs ...apierr.Code) api.Operation {
	op := operation(id, method, path, summary, description, append(errs, apierr.NotFound)...)
	op.Tags = []string{"Annotation queues"}
	return op
}

// RegisterQueues declares the operations of the annotation queues on a.
func RegisterQueues(a *api.API, s *QueueService) {
	registerQueueChanges(a, s)
	registerQueueDelete(a, s)
	registerQueueItems(a, s)
	registerQueueWork(a, s)
	registerQueueConversations(a, s)
}

func registerQueueChanges(a *api.API, s *QueueService) {
	list := queueOperation("listAnnotationQueues", http.MethodGet, queuesPath, "Annotation queues of an environment",
		"Oldest first, with the fields each one asks for and its items by status. Archived queues only with `includeArchived`.")
	list.MCP = &api.MCP{Expose: true}
	api.Register(a, list, guard.Can("score", "read"), func(ctx context.Context, t guard.Tenant, in *queuesInput) (*queuesOutput, error) {
		ref := QueueRef{ProjectID: in.ProjectID, EnvironmentID: in.EnvironmentID}
		views, err := s.List(ctx, tenant.From(t), ref, in.IncludeArchived)
		if err != nil {
			return nil, err
		}
		return &queuesOutput{Body: slicesx.Map(views, toQueueBody)}, nil
	})
	api.Register(a, queueOperation("createAnnotationQueue", http.MethodPost, queuesPath, "Create an annotation queue",
		"409 `LIMIT_EXCEEDED` at `annotation_queues.max`.", apierr.LimitExceeded),
		guard.Can("score", "annotate"), func(ctx context.Context, t guard.Tenant, in *createQueueInput) (*queueOutput, error) {
			ref := QueueRef{ProjectID: in.ProjectID, EnvironmentID: in.EnvironmentID}
			return queueAnswer(s.Create(ctx, tenant.From(t), ref, in.Body.Name, in.Body.FieldIDs))
		})
	api.Register(a, queueOperation("renameAnnotationQueue", http.MethodPatch, queueRoute, "Rename an annotation queue", ""),
		guard.Can("score", "annotate"), func(ctx context.Context, t guard.Tenant, in *renameQueueInput) (*queueOutput, error) {
			return queueAnswer(s.Rename(ctx, tenant.From(t), in.ref(), in.Body.Name))
		})
	api.Register(a, queueOperation("archiveAnnotationQueue", http.MethodPost, queueRoute+"/archive", "Archive an annotation queue",
		"The queue leaves the list and can no longer be worked; its items and their scores are kept."),
		guard.Can("score", "annotate"), func(ctx context.Context, t guard.Tenant, in *QueuePath) (*queueOutput, error) {
			return queueAnswer(s.Archive(ctx, tenant.From(t), in.ref()))
		})
}

// registerQueueDelete declares the removal of a queue, which needs the permission that configures the evaluations.
func registerQueueDelete(a *api.API, s *QueueService) {
	remove := queueOperation("deleteAnnotationQueue", http.MethodDelete, queueRoute, "Delete an annotation queue",
		"Active or archived. Its items go with it; the scores given in it stay. It no longer counts for the limits. Owner and admin.")
	remove.SuccessStatus = http.StatusNoContent
	api.Register(a, remove, guard.Can("score", "configure"), func(ctx context.Context, t guard.Tenant, in *QueuePath) (*struct{}, error) {
		if err := s.Delete(ctx, tenant.From(t), in.ref()); err != nil {
			return nil, err
		}
		return &struct{}{}, nil
	})
}

func queueAnswer(v QueueView, err error) (*queueOutput, error) {
	if err != nil {
		return nil, err
	}
	return &queueOutput{Body: toQueueBody(v)}, nil
}

func registerQueueItems(a *api.API, s *QueueService) {
	api.Register(a, queueOperation("addAnnotationQueueItems", http.MethodPost, queueRoute+"/items", "Add turns to a queue",
		"By trace id, or the turns that the filters of the traces or conversations list match, at most 500 per request. A "+
			"turn is in a queue once. While `more` is true, send `nextCursor` as `cursor` with the same filter. 409 "+
			"`CONFLICT` for an archived queue; 409 `LIMIT_EXCEEDED` at "+
			"`annotation_queue_items.max` when no turn fits.",
		apierr.Conflict, apierr.LimitExceeded, apierr.Unavailable),
		guard.Can("score", "annotate"), func(ctx context.Context, t guard.Tenant, in *addTurnsInput) (*addedOutput, error) {
			out, err := s.Add(ctx, tenant.From(t), in.ref(), in.Body.selection())
			if err != nil {
				return nil, err
			}
			return &addedOutput{Body: AddedTurnsBody(out)}, nil
		})
	api.Register(a, queueOperation("listAnnotationQueueItems", http.MethodGet, queueRoute+"/items", "Items of a queue",
		"In the order they were added, paged with a cursor."),
		guard.Can("score", "read"), func(ctx context.Context, t guard.Tenant, in *itemsInput) (*itemsOutput, error) {
			page, err := s.Items(ctx, tenant.From(t), in.ref(), ItemQuery{Status: in.Status, Cursor: in.Cursor, Limit: in.Limit})
			if err != nil {
				return nil, err
			}
			out := &itemsOutput{}
			out.Body.NextCursor = page.NextCursor
			out.Body.Items = slicesx.Map(page.Items, func(v ItemView) QueueItemBody { return toItemBody(in.EnvironmentID, v) })
			return out, nil
		})
	api.Register(a, queueOperation("assignAnnotationQueueItem", http.MethodPost, itemRoute+"/assign", "Assign a queue item",
		"The item is then given to that member only, who must be able to annotate. A reservation in force stays until it ends. 409 `CONFLICT` for an item "+
			"that is not pending or an archived queue.", apierr.Conflict),
		guard.Can("score", "annotate"), func(ctx context.Context, t guard.Tenant, in *assignInput) (*itemOutput, error) {
			return itemAnswer(in.EnvironmentID)(s.Assign(ctx, tenant.From(t), in.ref(), in.ItemID, in.Body.UserID))
		})
}

func itemAnswer(environmentID string) func(ItemView, error) (*itemOutput, error) {
	return func(v ItemView, err error) (*itemOutput, error) {
		if err != nil {
			return nil, err
		}
		return &itemOutput{Body: toItemBody(environmentID, v)}, nil
	}
}

const reservationErrors = " 403 `FORBIDDEN` for a service key. 409 `CONFLICT` when the caller does not hold the reservation, or the queue is archived. Only renewing extends a reservation."

func registerQueueWork(a *api.API, s *QueueService) {
	api.Register(a, queueOperation("takeNextAnnotationQueueItem", http.MethodPost, queueRoute+"/next", "Take the next conversation of a queue",
		"Reserves for 10 minutes the free turns of one conversation: one with turns assigned to the caller first, then "+
			"unassigned, oldest first; never one where another person holds a turn. An assignee who can no longer annotate "+
			"counts as none. A caller who holds one gets it again. 403 `FORBIDDEN` for a service key. 409 `CONFLICT` for an archived queue.",
		apierr.Forbidden, apierr.Conflict),
		guard.Can("score", "annotate"), func(ctx context.Context, t guard.Tenant, in *QueuePath) (*nextOutput, error) {
			next, err := s.Next(ctx, tenant.From(t), in.ref())
			if err != nil {
				return nil, err
			}
			out := &nextOutput{}
			if next != nil {
				out.Body.Item = api.Some(toItemBody(in.EnvironmentID, next.Item))
				out.Body.Conversation = api.Some(toConversationBody(in.EnvironmentID, next.Conversation))
			}
			return out, nil
		})
	for _, move := range []struct{ id, name, summary, description string }{
		{"renewAnnotationQueueItem", MoveRenew, "Extend a reservation", "The reservation ends 10 minutes from now."},
		{"releaseAnnotationQueueItem", MoveRelease, "Give a turn back", "The item is free again."},
		{"skipAnnotationQueueItem", MoveSkip, "Skip a turn", "Closes the item with no score."},
	} {
		op := queueOperation(move.id, http.MethodPost, itemRoute+"/"+move.name, move.summary, move.description+reservationErrors,
			apierr.Forbidden, apierr.Conflict)
		api.Register(a, op, guard.Can("score", "annotate"), func(ctx context.Context, t guard.Tenant, in *ItemPath) (*itemOutput, error) {
			return itemAnswer(in.EnvironmentID)(s.Move(ctx, tenant.From(t), in.ref(), in.ItemID, move.name))
		})
	}
	registerComplete(a, s)
}

func registerComplete(a *api.API, s *QueueService) {
	api.Register(a, queueOperation("completeAnnotationQueueItem", http.MethodPost, itemRoute+"/complete", "Score a turn and close it",
		"Writes the scores of the caller on the trace and closes the item, both or neither. Only the fields the queue asks "+
			"for. On an item the caller already completed it writes nothing and answers 200 with no scores."+reservationErrors, apierr.Forbidden, apierr.Conflict),
		guard.Can("score", "annotate"), func(ctx context.Context, t guard.Tenant, in *completeInput) (*completedOutput, error) {
			inputs := slicesx.Map(in.Body.Scores, func(n NewScore) ScoreInput { return n.input(Target{}) })
			done, err := s.Complete(ctx, tenant.From(t), in.ref(), in.ItemID, inputs)
			if err != nil {
				return nil, err
			}
			out := &completedOutput{}
			out.Body.Item = toItemBody(in.EnvironmentID, done.Item)
			out.Body.WrittenScoresBody = WrittenScoresBody{
				Scores: slicesx.Map(done.Written.Scores, toScoreBody), CommentDropped: done.Written.CommentDropped,
			}
			return out, nil
		})
}
