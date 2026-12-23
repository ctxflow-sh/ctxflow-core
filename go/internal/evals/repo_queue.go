package evals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// queueCount is the queues of the live environments of the project that are not archived.
func queueCount(ctx context.Context, tx db.TenantTx, tenantID, projectID string) (ProjectQueueCountsRow, error) {
	n, err := New(db.Q(tx)).ProjectQueueCounts(ctx, ProjectQueueCountsParams{TenantID: tenantID, ProjectID: projectID})
	return n, db.Wrap(err, "count queues")
}

func insertQueue(ctx context.Context, tx db.TenantTx, p CreateQueueParams) (AnnotationQueue, error) {
	row, err := New(db.Q(tx)).CreateQueue(ctx, p)
	return row, db.Wrap(err, "insert queue")
}

func listQueues(ctx context.Context, tx db.TenantTx, env db.Environment, includeArchived bool) ([]AnnotationQueue, error) {
	rows, err := New(db.Q(tx)).ListEnvironmentQueues(ctx, ListEnvironmentQueuesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, IncludeArchived: includeArchived,
	})
	return rows, db.Wrap(err, "list queues")
}

// oneQueue maps the result of a query on one queue: no row is NOT_FOUND.
func oneQueue(row AnnotationQueue, err error, what string) (AnnotationQueue, error) {
	if errors.Is(err, db.ErrNoRows) {
		return AnnotationQueue{}, apierr.NewNotFound(queueNotFoundMessage)
	}
	return row, db.Wrap(err, what)
}

func queueByID(env db.Environment, id string) GetQueueParams {
	return GetQueueParams{TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ID: id}
}

// findQueue returns a queue of the environment; with lock, held until the transaction ends.
func findQueue(ctx context.Context, tx db.TenantTx, env db.Environment, id string, lock bool) (AnnotationQueue, error) {
	q := New(db.Q(tx))
	if lock {
		row, err := q.GetQueueForUpdate(ctx, GetQueueForUpdateParams(queueByID(env, id)))
		return oneQueue(row, err, "lock queue")
	}
	row, err := q.GetQueue(ctx, queueByID(env, id))
	return oneQueue(row, err, "get queue")
}

func renameQueue(ctx context.Context, tx db.TenantTx, env db.Environment, id, name string) (AnnotationQueue, error) {
	row, err := New(db.Q(tx)).SetQueueName(ctx, SetQueueNameParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ID: id, Name: name,
	})
	return oneQueue(row, err, "rename queue")
}

func archiveQueue(ctx context.Context, tx db.TenantTx, env db.Environment, id string) (AnnotationQueue, error) {
	row, err := New(db.Q(tx)).SetQueueArchived(ctx, SetQueueArchivedParams(queueByID(env, id)))
	return oneQueue(row, err, "archive queue")
}

// removeQueue removes a queue and its items; NOT_FOUND when the environment has no such queue.
func removeQueue(ctx context.Context, tx db.TenantTx, env db.Environment, id string) error {
	n, err := New(db.Q(tx)).DeleteQueue(ctx, DeleteQueueParams(queueByID(env, id)))
	if err != nil {
		return db.Wrap(err, "delete queue")
	}
	if n == 0 {
		return apierr.NewNotFound(queueNotFoundMessage)
	}
	return nil
}

// queueCounts returns the items of each queue by status.
func queueCounts(ctx context.Context, tx db.TenantTx, env db.Environment, queueIDs []string) (map[string]map[string]int64, error) {
	rows, err := New(db.Q(tx)).CountItemsByStatus(ctx, CountItemsByStatusParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, QueueIds: queueIDs,
	})
	if err != nil {
		return nil, db.Wrap(err, "queue counts")
	}
	out := make(map[string]map[string]int64, len(queueIDs))
	for _, r := range rows {
		if out[r.QueueID] == nil {
			out[r.QueueID] = map[string]int64{}
		}
		out[r.QueueID][r.Status] = r.Items
	}
	return out, nil
}

func queueSize(ctx context.Context, tx db.TenantTx, env db.Environment, queueID string) (int64, error) {
	n, err := New(db.Q(tx)).CountQueueItems(ctx, CountQueueItemsParams{TenantID: env.TenantID, ProjectID: env.ProjectID, QueueID: queueID})
	return n, db.Wrap(err, "queue size")
}

// queuedTraces returns the traces among traceIDs that the queue holds.
func queuedTraces(ctx context.Context, tx db.TenantTx, env db.Environment, queueID string, traceIDs []string) ([]string, error) {
	ids, err := New(db.Q(tx)).ListQueuedTraces(ctx, ListQueuedTracesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, QueueID: queueID, TraceIds: traceIDs,
	})
	return ids, db.Wrap(err, "queued traces")
}

// presentTraces returns the traces among traceIDs that have a span to show.
func presentTraces(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) ([]string, error) {
	ids, err := New(db.Q(tx)).ListPresentTraces(ctx, ListPresentTracesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceIds: traceIDs,
		ReceivedFrom: env.ReceivedFrom(),
	})
	return ids, db.Wrap(err, "present traces")
}

// insertItems adds the traces to the queue, in order, and returns how many it added.
func insertItems(ctx context.Context, tx db.TenantTx, env db.Environment, queueID string, traceIDs []string) (int64, error) {
	type item struct {
		ID      string `json:"id"`
		TraceID string `json:"trace_id"`
	}
	items, err := json.Marshal(slicesx.Map(traceIDs, func(id string) item { return item{ID: uuid.NewString(), TraceID: id} }))
	if err != nil {
		return 0, fmt.Errorf("encode queue items: %w", err)
	}
	n, err := New(db.Q(tx)).InsertQueueItems(ctx, InsertQueueItemsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, QueueID: queueID, Items: items,
	})
	return n, db.Wrap(err, "insert queue items")
}

func listItems(ctx context.Context, tx db.TenantTx, p ListQueueItemsParams) ([]AnnotationQueueItem, error) {
	rows, err := New(db.Q(tx)).ListQueueItems(ctx, p)
	return rows, db.Wrap(err, "list queue items")
}

// closedItem is a done item as ItemSources reads it.
type closedItem struct {
	ID          string `json:"id"`
	TraceID     string `json:"trace_id"`
	CompletedBy string `json:"completed_by"`
}

// otherSources returns, by item id, the sources that scored each closed item besides the person who closed it. Scores
// created before createdFrom are not counted.
func otherSources(ctx context.Context, tx db.TenantTx, env db.Environment, items []closedItem, createdFrom time.Time) (map[string][]string, error) {
	if len(items) == 0 {
		return nil, nil
	}
	encoded, err := json.Marshal(items)
	if err != nil {
		return nil, fmt.Errorf("encode closed items: %w", err)
	}
	authors, err := hiddenAuthors(ctx, tx, env)
	if err != nil {
		return nil, err
	}
	rows, err := New(db.Q(tx)).ItemSources(ctx, ItemSourcesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Items: encoded,
		CreatedFrom: createdFrom, HiddenAuthors: authors,
	})
	if err != nil {
		return nil, db.Wrap(err, "item sources")
	}
	out := map[string][]string{}
	for _, r := range rows {
		out[r.ItemID] = append(out[r.ItemID], r.Source)
	}
	return out, nil
}

// oneItem maps the result of a query on one item: no row is NOT_FOUND.
func oneItem(row AnnotationQueueItem, err error, what string) (AnnotationQueueItem, error) {
	if errors.Is(err, db.ErrNoRows) {
		return AnnotationQueueItem{}, apierr.NewNotFound(itemNotFoundMessage)
	}
	return row, db.Wrap(err, what)
}

// lockItem returns an item of the queue, locked until the transaction ends, and whether the user holds it now.
func lockItem(ctx context.Context, tx db.TenantTx, env db.Environment, queueID, itemID, userID string) (AnnotationQueueItem, bool, error) {
	row, err := New(db.Q(tx)).LockQueueItem(ctx, LockQueueItemParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, QueueID: queueID, ID: itemID,
		UserID: userID,
	})
	item, err := oneItem(row.AnnotationQueueItem, err, "lock queue item")
	return item, row.Held, err
}

func renewItem(ctx context.Context, tx db.TenantTx, item AnnotationQueueItem) (AnnotationQueueItem, error) {
	row, err := New(db.Q(tx)).RenewQueueItem(ctx, RenewQueueItemParams{
		TenantID: item.TenantID, ProjectID: item.ProjectID, ID: item.ID, Seconds: claimSeconds,
	})
	return oneItem(row, err, "renew queue item")
}

func releaseItem(ctx context.Context, tx db.TenantTx, item AnnotationQueueItem) (AnnotationQueueItem, error) {
	row, err := New(db.Q(tx)).ReleaseQueueItem(ctx, ReleaseQueueItemParams{TenantID: item.TenantID, ProjectID: item.ProjectID, ID: item.ID})
	return oneItem(row, err, "release queue item")
}

// closeItem ends an item as done or skipped by the user.
func closeItem(ctx context.Context, tx db.TenantTx, item AnnotationQueueItem, status, userID string) (AnnotationQueueItem, error) {
	row, err := New(db.Q(tx)).CloseQueueItem(ctx, CloseQueueItemParams{
		TenantID: item.TenantID, ProjectID: item.ProjectID, ID: item.ID, Status: status, UserID: userID,
	})
	return oneItem(row, err, "close queue item")
}

func assignItem(ctx context.Context, tx db.TenantTx, item AnnotationQueueItem, assignee *string) (AnnotationQueueItem, error) {
	row, err := New(db.Q(tx)).AssignQueueItem(ctx, AssignQueueItemParams{
		TenantID: item.TenantID, ProjectID: item.ProjectID, ID: item.ID, AssignedTo: assignee,
	})
	return oneItem(row, err, "assign queue item")
}

// requireAnnotator is VALIDATION on userId when the user is no member of the organization.
func requireAnnotator(ctx context.Context, tx db.TenantTx, tenantID, userID string) error {
	found, err := New(db.Q(tx)).AnnotatorExists(ctx, AnnotatorExistsParams{
		OrganizationID: tenantID, UserID: userID, AnnotatorRoles: annotatorRoles(),
	})
	if err != nil {
		return fmt.Errorf("annotator exists: %w", err)
	}
	if found {
		return nil
	}
	return invalidAt(notAnnotatorMessage, "userId")
}

// holdQueue returns a queue held until the transaction ends, before several of its items are changed.
func holdQueue(ctx context.Context, tx db.TenantTx, env db.Environment, id string) (AnnotationQueue, error) {
	row, err := New(db.Q(tx)).LockQueueForWork(ctx, LockQueueForWorkParams(queueByID(env, id)))
	return oneQueue(row, err, "lock queue for work")
}

// conversationRows reads a page of the conversations of a queue; with only, of that conversation.
func conversationRows(ctx context.Context, tx db.TenantTx, env db.Environment, queueID string, only *string, after pageCursor, limit int,
) ([]ListQueueConversationsRow, error) {
	rows, err := New(db.Q(tx)).ListQueueConversations(ctx, ListQueueConversationsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, QueueID: queueID,
		ReceivedFrom: env.ReceivedFrom(), Only: only, AfterAt: after.At, AfterID: after.ID, PageLimit: wire.Int32(limit),
	})
	return rows, db.Wrap(err, "list queue conversations")
}

// pickConversation is the conversation the user works next, empty when none is free for them.
func pickConversation(ctx context.Context, tx db.TenantTx, env db.Environment, queueID, userID string) (string, error) {
	id, err := New(db.Q(tx)).PickQueueConversation(ctx, PickQueueConversationParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, QueueID: queueID, UserID: userID,
		ReceivedFrom: env.ReceivedFrom(), AnnotatorRoles: annotatorRoles(),
	})
	if errors.Is(err, db.ErrNoRows) {
		return "", nil
	}
	return id, db.Wrap(err, "pick conversation")
}

func itemsByID(ctx context.Context, tx db.TenantTx, env db.Environment, queueID string, ids []string) ([]AnnotationQueueItem, error) {
	rows, err := New(db.Q(tx)).ListItemsByIDs(ctx, ListItemsByIDsParams{TenantID: env.TenantID, ProjectID: env.ProjectID, QueueID: queueID, Ids: ids})
	return rows, db.Wrap(err, "list items by id")
}

func lockItems(ctx context.Context, tx db.TenantTx, env db.Environment, queueID, userID string, ids []string) ([]LockQueueItemsRow, error) {
	rows, err := New(db.Q(tx)).LockQueueItems(ctx, LockQueueItemsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, QueueID: queueID, UserID: userID, Ids: ids, AnnotatorRoles: annotatorRoles(),
	})
	return rows, db.Wrap(err, "lock queue items")
}

// reserveItems reserves the items for the user and releases the other ones they hold in the queue.
func reserveItems(ctx context.Context, tx db.TenantTx, env db.Environment, queueID, userID string, ids, fresh []string) error {
	q := New(db.Q(tx))
	err := q.ReleaseOtherClaims(ctx, ReleaseOtherClaimsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, QueueID: queueID, UserID: userID, Kept: ids,
	})
	if err != nil {
		return db.Wrap(err, "release other claims")
	}
	return db.Wrap(q.ClaimItemsByID(ctx, ClaimItemsByIDParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, UserID: userID, Seconds: claimSeconds, Ids: fresh,
	}), "claim items")
}

func releaseItems(ctx context.Context, tx db.TenantTx, env db.Environment, ids []string) error {
	err := New(db.Q(tx)).ReleaseItemsByID(ctx, ReleaseItemsByIDParams{TenantID: env.TenantID, ProjectID: env.ProjectID, Ids: ids})
	return db.Wrap(err, "release items")
}

func closeItems(ctx context.Context, tx db.TenantTx, env db.Environment, userID, status string, ids []string) error {
	err := New(db.Q(tx)).CloseItemsByID(ctx, CloseItemsByIDParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, UserID: userID, Status: status, Ids: ids,
	})
	return db.Wrap(err, "close items")
}

// renewItems extends the reservation of the items the user holds.
func renewItems(ctx context.Context, tx db.TenantTx, env db.Environment, userID string, ids []string) error {
	err := New(db.Q(tx)).ClaimItemsByID(ctx, ClaimItemsByIDParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, UserID: userID, Seconds: claimSeconds, Ids: ids,
	})
	return db.Wrap(err, "renew items")
}

func scoredTraces(ctx context.Context, tx db.TenantTx, env db.Environment, userID string, traceIDs []string) ([]string, error) {
	ids, err := New(db.Q(tx)).ListScoredTraces(ctx, ListScoredTracesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, UserID: userID, TraceIds: traceIDs,
	})
	return ids, db.Wrap(err, "scored traces")
}

func conversationTraces(ctx context.Context, tx db.TenantTx, env db.Environment, ref string) ([]string, error) {
	ids, err := New(db.Q(tx)).ListConversationTraces(ctx, ListConversationTracesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ConversationRef: ref,
		ReceivedFrom: env.ReceivedFrom(),
	})
	return ids, db.Wrap(err, "conversation traces")
}
