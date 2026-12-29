package evals

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/pagecursor"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/textx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// TraceLister is the list of traces of an environment, to add the turns a filter matches.
type TraceLister interface {
	ListTraces(ctx context.Context, c tenant.Context, environmentID string, q trace.Query) (trace.Page, error)
}

// ConversationFilter is the filters of the list of conversations. A zero bound takes the default of the list.
type ConversationFilter struct {
	From, To              time.Time
	Agent, User, Document string
	// Active bounds the window by the activity of a conversation, not by its start.
	Active bool
	Kind   string
}

// ConversationTurns gives the turns of the conversations a filter matches.
type ConversationTurns interface {
	// ConversationTraceIDs returns at most limit of them after cursor, and the cursor of the rest, empty at the end.
	ConversationTraceIDs(ctx context.Context, c tenant.Context, environmentID string, f ConversationFilter, cursor string,
		limit int) ([]string, string, error)
}

// QueueService holds the use cases of the annotation queues.
type QueueService struct {
	scores        *Service
	traces        TraceLister
	conversations ConversationTurns
}

// NewQueueService returns the queues that write their scores through scores.
func NewQueueService(scores *Service, traces TraceLister, conversations ConversationTurns) *QueueService {
	return &QueueService{scores: scores, traces: traces, conversations: conversations}
}

// QueueRef names a queue of an environment; a list and a create use no QueueID.
type QueueRef struct{ ProjectID, EnvironmentID, QueueID string }

// QueueView is a queue with the fields it asks for now and its items by status.
type QueueView struct {
	Queue                  AnnotationQueue
	Fields                 []ScoreConfig
	Pending, Done, Skipped int64
}

// run runs fn in a transaction on the environment of ref.
func (s *QueueService) run(ctx context.Context, c tenant.Context, ref QueueRef, snapshot bool,
	fn func(context.Context, db.TenantTx, db.Environment) error,
) error {
	if !textx.IsStorable(ref.QueueID) {
		return apierr.NewNotFound(queueNotFoundMessage)
	}
	return s.scores.inEnvironment(ctx, c, ref.ProjectID, ref.EnvironmentID, snapshot, fn)
}

// views completes the queues with their fields and counts.
func views(ctx context.Context, tx db.TenantTx, env db.Environment, queues []AnnotationQueue) ([]QueueView, error) {
	fields, err := loadFields(ctx, tx, env.TenantID, env.ProjectID)
	if err != nil {
		return nil, err
	}
	settings, err := loadSettings(ctx, tx, env.TenantID, env.ProjectID)
	if err != nil {
		return nil, err
	}
	counts, err := queueCounts(ctx, tx, env, slicesx.Map(queues, func(q AnnotationQueue) string { return q.ID }))
	if err != nil {
		return nil, err
	}
	return slicesx.Map(queues, func(q AnnotationQueue) QueueView {
		view := QueueView{Queue: q, Fields: askedFields(q, fields, settings.StoreText)}
		n := counts[q.ID]
		view.Pending, view.Done, view.Skipped = n[ItemPending], n[ItemDone], n[ItemSkipped]
		return view
	}), nil
}

// List returns the queues of an environment, oldest first; the archived ones only on request.
func (s *QueueService) List(ctx context.Context, c tenant.Context, ref QueueRef, includeArchived bool) (out []QueueView, err error) {
	err = s.run(ctx, c, ref, true, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		queues, err := listQueues(ctx, tx, env, includeArchived)
		if err != nil {
			return err
		}
		out, err = views(ctx, tx, env, queues)
		return err
	})
	return out, err
}

// Create adds a queue that asks for the fields.
func (s *QueueService) Create(ctx context.Context, c tenant.Context, ref QueueRef, name string, fieldIDs []string) (out QueueView, err error) {
	name, err = trimName(name)
	if err != nil {
		return QueueView{}, err
	}
	effective, err := s.scores.FieldLimits(ctx, c.TenantID)
	if err != nil {
		return QueueView{}, err
	}
	err = s.run(ctx, c, ref, false, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		fields, err := loadFields(ctx, tx, env.TenantID, env.ProjectID)
		if err != nil {
			return err
		}
		if err := checkAskable(fieldIDs, fields); err != nil {
			return err
		}
		// The lock keeps concurrent creates from passing the limit together.
		if err := lockAdvisory(ctx, tx, []string{"annotation_queues:" + env.ProjectID}); err != nil {
			return err
		}
		n, err := queueCount(ctx, tx, env.TenantID, env.ProjectID)
		if err != nil {
			return err
		}
		if err := checkQueueRoom(effective, n); err != nil {
			return err
		}
		q, err := insertQueue(ctx, tx, CreateQueueParams{
			ID: uuid.NewString(), TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
			Name: name, ScoreConfigIds: fieldIDs, CreatedBy: c.AuditRef(),
		})
		if err != nil {
			return err
		}
		out, err = slicesx.First(views(ctx, tx, env, []AnnotationQueue{q}))
		return err
	})
	return out, err
}

// checkQueueRoom is LIMIT_EXCEEDED when the project holds all the queues it may, archived ones aside or in all.
func checkQueueRoom(effective limits.Effective, n ProjectQueueCountsRow) error {
	if err := effective.Check(limits.AnnotationQueuesMax, n.Active); err != nil {
		return err
	}
	return effective.Check(limits.AnnotationQueuesTotalMax, n.Total)
}

// Rename changes the name of a queue.
func (s *QueueService) Rename(ctx context.Context, c tenant.Context, ref QueueRef, name string) (QueueView, error) {
	name, err := trimName(name)
	if err != nil {
		return QueueView{}, err
	}
	return s.change(ctx, c, ref, func(ctx context.Context, tx db.TenantTx, env db.Environment) (AnnotationQueue, error) {
		return renameQueue(ctx, tx, env, ref.QueueID, name)
	})
}

// Archive takes a queue out of work; its items and their scores stay.
func (s *QueueService) Archive(ctx context.Context, c tenant.Context, ref QueueRef) (QueueView, error) {
	return s.change(ctx, c, ref, func(ctx context.Context, tx db.TenantTx, env db.Environment) (AnnotationQueue, error) {
		return archiveQueue(ctx, tx, env, ref.QueueID)
	})
}

// Delete removes a queue, archived or not, with its items. The scores people gave in it stay.
func (s *QueueService) Delete(ctx context.Context, c tenant.Context, ref QueueRef) error {
	return s.run(ctx, c, ref, false, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		return removeQueue(ctx, tx, env, ref.QueueID)
	})
}

func (s *QueueService) change(ctx context.Context, c tenant.Context, ref QueueRef,
	write func(context.Context, db.TenantTx, db.Environment) (AnnotationQueue, error),
) (out QueueView, err error) {
	err = s.run(ctx, c, ref, false, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		q, err := write(ctx, tx, env)
		if err != nil {
			return err
		}
		out, err = slicesx.First(views(ctx, tx, env, []AnnotationQueue{q}))
		return err
	})
	return out, err
}

// open is NOT_FOUND for a queue that does not exist and CONFLICT for an archived one.
func open(q AnnotationQueue, err error) error {
	if err == nil && q.ArchivedAt != nil {
		return apierr.NewConflict(queueArchivedMessage)
	}
	return err
}

// Selection is the turns to add to a queue: one of TraceIDs, Traces, Conversations and ConversationRef is set. Cursor goes on with a
// filter where an earlier request stopped.
type Selection struct {
	TraceIDs      []string
	Traces        *trace.Query
	Conversations *ConversationFilter
	// ConversationRef names one conversation, all of whose turns are added.
	ConversationRef string
	Cursor          string
}

// Added is the outcome of adding turns to a queue.
type Added struct {
	Added, AlreadyThere int
	// LeftOut are the turns selected that are not in the queue: no such trace, or no room for it.
	LeftOut int
	// More is true when NextCursor is set: the filter has further turns and the queue has room for them.
	More       bool
	NextCursor *string
	// QueueFull is true when the queue has no room left and the filter was not read to its end.
	QueueFull bool
}

// Add puts the selected turns in the queue, at most maxTurnsPerAdd of them.
func (s *QueueService) Add(ctx context.Context, c tenant.Context, ref QueueRef, sel Selection) (out Added, err error) {
	if err := checkSelection(sel); err != nil {
		return Added{}, err
	}
	effective, err := s.scores.FieldLimits(ctx, c.TenantID)
	if err != nil {
		return Added{}, err
	}
	// The queue is checked before the filter is read, which runs in transactions of its own.
	if err := s.run(ctx, c, ref, true, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		return open(findQueue(ctx, tx, env, ref.QueueID, false))
	}); err != nil {
		return Added{}, err
	}
	traceIDs, next, err := s.selected(ctx, c, ref, sel)
	if err != nil {
		return Added{}, err
	}
	err = s.onOpenQueue(ctx, c, ref, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		var full bool
		out, full, err = addTraces(ctx, tx, env, effective, ref.QueueID, traceIDs)
		switch {
		case next == "":
		case full:
			out.QueueFull = true
		default:
			out.More, out.NextCursor = true, &next
		}
		return err
	})
	return out, err
}

// addTraces adds the traces the queue lacks, as far as its limit allows; full is true when it has no room left. The
// caller holds the queue.
func addTraces(ctx context.Context, tx db.TenantTx, env db.Environment, effective limits.Effective, queueID string,
	traceIDs []string,
) (out Added, full bool, err error) {
	queued, err := queuedTraces(ctx, tx, env, queueID, traceIDs)
	if err != nil {
		return Added{}, false, err
	}
	fresh := slicesx.Filter(traceIDs, func(id string) bool { return !slices.Contains(queued, id) })
	present, err := presentTraces(ctx, tx, env, fresh)
	if err != nil {
		return Added{}, false, err
	}
	insert := slicesx.Filter(fresh, func(id string) bool { return slices.Contains(present, id) })
	size, err := queueSize(ctx, tx, env, queueID)
	if err != nil {
		return Added{}, false, err
	}
	room := max(effective.Cap(limits.AnnotationQueueItemsMax, int(size)+len(insert))-int(size), 0)
	if room == 0 && len(insert) > 0 {
		return Added{}, true, effective.Check(limits.AnnotationQueueItemsMax, size)
	}
	added, err := insertItems(ctx, tx, env, queueID, insert[:min(room, len(insert))])
	if err != nil {
		return Added{}, false, err
	}
	total := int(size) + int(added)
	full = effective.Cap(limits.AnnotationQueueItemsMax, total+1) <= total
	return Added{Added: int(added), AlreadyThere: len(queued), LeftOut: len(fresh) - int(added)}, full, nil
}

func checkSelection(sel Selection) error {
	given := 0
	for _, set := range []bool{sel.TraceIDs != nil, sel.Traces != nil, sel.Conversations != nil, sel.ConversationRef != ""} {
		if set {
			given++
		}
	}
	if given != 1 {
		return apierr.NewInvalid(oneSelectionMessage)
	}
	if sel.Cursor != "" && sel.TraceIDs != nil {
		return apierr.NewInvalid(cursorNeedsFilter, "cursor")
	}
	return checkTraceIDs(sel.TraceIDs)
}

// selected is the distinct trace ids of the selection, in its order, and the cursor of the rest of its filter.
func (s *QueueService) selected(ctx context.Context, c tenant.Context, ref QueueRef, sel Selection) (ids []string, next string, err error) {
	switch {
	case sel.Traces != nil:
		q := *sel.Traces
		q.Cursor = sel.Cursor
		ids, next, err = s.listed(ctx, c, ref.EnvironmentID, q)
	case sel.Conversations != nil:
		ids, next, err = s.conversations.ConversationTraceIDs(ctx, c, ref.EnvironmentID, *sel.Conversations, sel.Cursor, maxTurnsPerAdd)
	case sel.ConversationRef != "":
		ids, next, err = s.queuedConversation(ctx, c, ref, sel.ConversationRef, sel.Cursor)
	default:
		ids = sel.TraceIDs
	}
	return slicesx.Distinct(ids, slicesx.Self), next, err
}

// listed is the traces of the pages of the list the query filters, newest first, from its cursor. A page is never cut,
// so the cursor after the last one read loses no trace.
func (s *QueueService) listed(ctx context.Context, c tenant.Context, environmentID string, q trace.Query) ([]string, string, error) {
	q.Sort = "newest"
	var ids []string
	// A filtered page may be short, so the pages are counted as well as the traces.
	for pages := 0; pages < 2*maxTurnsPerAdd/100 && len(ids) < maxTurnsPerAdd; pages++ {
		q.Limit = wire.Int32(min(100, maxTurnsPerAdd-len(ids)))
		page, err := s.traces.ListTraces(ctx, c, environmentID, q)
		if err != nil {
			return nil, "", err
		}
		for _, t := range page.Items {
			ids = append(ids, t.TraceID)
		}
		if page.NextCursor == nil {
			return ids, "", nil
		}
		q.Cursor = *page.NextCursor
	}
	return ids, q.Cursor, nil
}

// ItemView is a queue item. OtherSources is set for a done item only: the sources that scored its trace besides the
// person who completed it.
type ItemView struct {
	Item         AnnotationQueueItem
	OtherSources []string
}

// ItemQuery is the filter and the page of the items of a queue.
type ItemQuery struct {
	Status, Cursor string
	Limit          int
}

// ItemPage is a page of items in the order they were added.
type ItemPage struct {
	Items      []ItemView
	NextCursor *string
}

// filters identifies what a cursor of the items was read with.
func (q ItemQuery) filters(queueID string) string {
	return strings.Join([]string{queueID, q.Status}, "/")
}

// after is the position the page starts after.
func (q ItemQuery) after(queueID string) (pageCursor, error) {
	if q.Cursor == "" {
		return pageCursor{ID: uuid.Nil.String()}, nil
	}
	c, err := decodePageCursor(q.Cursor)
	if err == nil && c.Filters != q.filters(queueID) {
		return pageCursor{}, invalidCursor()
	}
	return c, err
}

// readQueue runs fn on a snapshot of the environment of a queue that exists.
func (s *QueueService) readQueue(ctx context.Context, c tenant.Context, ref QueueRef,
	fn func(context.Context, db.TenantTx, db.Environment) error,
) error {
	return s.run(ctx, c, ref, true, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if _, err := findQueue(ctx, tx, env, ref.QueueID, false); err != nil {
			return err
		}
		return fn(ctx, tx, env)
	})
}

// onOpenQueue runs fn holding the queue, which is not archived, until the transaction ends.
func (s *QueueService) onOpenQueue(ctx context.Context, c tenant.Context, ref QueueRef,
	fn func(context.Context, db.TenantTx, db.Environment) error,
) error {
	return s.run(ctx, c, ref, false, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := open(findQueue(ctx, tx, env, ref.QueueID, true)); err != nil {
			return err
		}
		return fn(ctx, tx, env)
	})
}

// Items returns a page of the items of a queue.
func (s *QueueService) Items(ctx context.Context, c tenant.Context, ref QueueRef, q ItemQuery) (out ItemPage, err error) {
	after, err := q.after(ref.QueueID)
	if err != nil {
		return ItemPage{}, err
	}
	err = s.readQueue(ctx, c, ref, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		rows, err := listItems(ctx, tx, ListQueueItemsParams{
			TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, QueueID: ref.QueueID,
			Status: ptrx.NilIfZero(q.Status), AfterAt: after.At, AfterID: after.ID, PageLimit: wire.Int32(q.Limit + 1),
		})
		if err != nil {
			return err
		}
		page := pagecursor.Cut(rows, q.Limit, func(last AnnotationQueueItem) string {
			return pagecursor.Encode(pageCursor{At: last.CreatedAt, ID: last.ID, Filters: q.filters(ref.QueueID)})
		})
		out.NextCursor = page.Next
		out.Items, err = itemViews(ctx, tx, env, page.Items)
		return err
	})
	return out, err
}

// itemViews is the items as a reader sees them: a reservation that ended is not shown.
func itemViews(ctx context.Context, tx db.TenantTx, env db.Environment, rows []AnnotationQueueItem) ([]ItemView, error) {
	settings, err := loadSettings(ctx, tx, env.TenantID, env.ProjectID)
	if err != nil {
		return nil, err
	}
	var closed []closedItem
	for _, r := range rows {
		if r.Status == ItemDone && r.CompletedBy != nil {
			closed = append(closed, closedItem{ID: r.ID, TraceID: r.TraceID, CompletedBy: *r.CompletedBy})
		}
	}
	sources, err := otherSources(ctx, tx, env, closed, env.RaiseToFloor(time.Time{}))
	if err != nil {
		return nil, err
	}
	return slicesx.Map(rows, func(r AnnotationQueueItem) ItemView {
		if r.ClaimedUntil != nil && !r.ClaimedUntil.After(settings.Now) {
			r.ClaimedBy, r.ClaimedUntil = nil, nil
		}
		out := ItemView{Item: r}
		if r.Status == ItemDone {
			out.OtherSources = append([]string{}, sources[r.ID]...)
		}
		return out
	}), nil
}
