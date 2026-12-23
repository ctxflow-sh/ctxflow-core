//go:build integration

package evals

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// reservation is how long a person holds an item taken with next.
const reservation = 10 * time.Minute

type queueSuite struct{ *suite }

// queue is an annotation queue of a case, in a project of its own with the fields it asks for.
type queue struct {
	tenant                      harness.Tenant
	id                          string
	rating, correctness, remark string
}

func (q queue) route() string { return harness.QueuesRoute(q.tenant) + "/" + q.id }

// person is a member of organization A with a session.
type person struct {
	id   string
	cred harness.Credential
}

func TestAnnotationQueues(t *testing.T) {
	s := harness.StartServer(t)
	f := &queueSuite{&suite{s: s, w: harness.SeedWorld(t, s)}}
	t.Run("two people and then twenty callers at once never take the same item", f.parallelNext)
	t.Run("an abandoned reservation is available after its end and completing closes the item", f.abandoned)
	t.Run("deleting a queue keeps its scores, and a member gets 403", f.deleteKeepsScores)
	t.Run("two people never take the same conversation; to finish closes the scored turns and skips the rest", f.conversations)
}

func (f *queueSuite) people(t *testing.T, count int) []person {
	t.Helper()
	out := make([]person, count)
	for i := range out {
		m := harness.SeedMember(t, f.w.A.Tenant, harness.MemberOpts{Role: harness.RoleMember})
		out[i] = person{m.UserID, harness.Credential{Cookie: m.Cookie}}
	}
	return out
}

// newQueue creates a project with three fields, ingests the turns of traces 1 to turns and queues them all.
func (f *queueSuite) newQueue(t *testing.T, label string, turns int) queue {
	t.Helper()
	q := queue{tenant: harness.SeedProject(t, f.w.A.Tenant, label)}
	field := func(name, valueType string) string {
		return f.create(t, f.owner(), q.tenant.ProjectID, map[string]any{"name": name, "valueType": valueType}).ID
	}
	q.rating, q.correctness, q.remark = field("rating", "like"), field("correctness", "number"), field("remark", "text")
	spans := make([]harness.OTLPSpan, turns)
	traces := make([]string, turns)
	for i := range spans {
		traces[i] = harness.TraceOf(i + 1)
		spans[i] = harness.WireSpan(harness.WireSpanOptions{
			TraceID: traces[i], SpanID: harness.SpanOf(i + 1), Name: "agent",
			Attributes: []harness.KeyValue{harness.Attribute("openinference.span.kind", "AGENT")},
		})
	}
	harness.IngestSpans(t, f.s, q.tenant, spans...)
	q.id = harness.CreateQueue(t, f.s, f.owner(), q.tenant, label, q.rating, q.correctness, q.remark)
	harness.AddToQueue(t, f.s, f.owner(), q.tenant, q.id, traces...)
	return q
}

// nextAtOnce calls next as each person at the same time.
func (f *queueSuite) nextAtOnce(t *testing.T, q queue, people []person) []harness.QueueItem {
	t.Helper()
	creds := harness.Pluck(people, func(p person) harness.Credential { return p.cred })
	out := make([]harness.QueueItem, len(people))
	for i, r := range harness.APIAsEach(t, f.s, creds, http.MethodPost, q.route()+"/next") {
		item := harness.Deref(t, harness.NextAnswer(t, r), "item")
		harness.Equal(t, "claimedBy", harness.Deref(t, item.ClaimedBy, "claimedBy"), people[i].id)
		out[i] = item
	}
	return out
}

// assertDistinct checks that no two of the items are the same and that the database holds each reservation.
func assertDistinct(t *testing.T, q queue, items []harness.QueueItem) {
	t.Helper()
	ids := harness.Pluck(items, func(i harness.QueueItem) string { return i.ID })
	slices.Sort(ids)
	harness.Equal(t, "distinct items", len(slices.Compact(ids)), len(items))
	for _, item := range items {
		harness.Equal(t, "claimed_by", harness.One[string](t, `select claimed_by from annotation_queue_item where id = $1 and queue_id = $2`,
			item.ID, q.id), harness.Deref(t, item.ClaimedBy, "claimedBy"))
	}
}

func (f *queueSuite) parallelNext(t *testing.T) {
	q := f.newQueue(t, "parallel", 30)
	people := f.people(t, 22)
	start := time.Now()
	two := f.nextAtOnce(t, q, people[:2])
	assertDistinct(t, q, two)
	until := harness.ParseTime(t, harness.Deref(t, two[0].ClaimedUntil, "claimedUntil"))
	if until.Before(start.Add(reservation-time.Minute)) || until.After(time.Now().Add(reservation+time.Minute)) {
		t.Errorf("claimedUntil %s is not 10 minutes from the reservation at %s", until, start)
	}
	twenty := f.nextAtOnce(t, q, people[2:])
	assertDistinct(t, q, append(slices.Clone(two), twenty...))

	again := harness.Deref(t, harness.NextItem(t, f.s, people[0].cred, q.tenant, q.id), "item")
	harness.Equal(t, "a person who holds an item gets the same one", again.ID, two[0].ID)
	harness.Equal(t, "reserved items", harness.One[int](t, `select count(*)::int from annotation_queue_item
		where queue_id = $1 and claimed_by is not null`, q.id), 22)
}

// itemRow is what the database holds of the item and its scores.
type itemRow struct {
	Status      string  `db:"status"`
	ClaimedBy   *string `db:"claimed_by"`
	CompletedBy *string `db:"completed_by"`
	Completed   bool    `db:"completed"`
}

func rowOfItem(t *testing.T, id string) itemRow {
	t.Helper()
	return harness.Only(t, harness.Rows[itemRow](t, `select status, claimed_by, completed_by, completed_at is not null as completed
		from annotation_queue_item where id = $1`, id), "item rows")
}

// completion is a complete of the item with a score of each field.
func completion(q queue) map[string]any {
	return map[string]any{"scores": []any{
		map[string]any{"fieldId": q.rating, "like": true},
		map[string]any{"fieldId": q.correctness, "number": 0.7, "comment": "close"},
		map[string]any{"fieldId": q.remark, "text": "checked by hand"},
	}}
}

// assertLate checks that complete by the earlier holder answers 409 and writes nothing.
func (f *queueSuite) assertLate(t *testing.T, q queue, holder person, itemID string) {
	t.Helper()
	tenantID := f.w.A.Tenant.TenantID
	before, row := harness.SnapshotTenant(t, tenantID), rowOfItem(t, itemID)
	r := harness.API(t, f.s, holder.cred, http.MethodPost, q.route()+"/items/"+itemID+"/complete", completion(q))
	harness.AssertCode(t, r, http.StatusConflict, "CONFLICT")
	harness.Equal(t, "scores", len(harness.ScoreRows(t, q.tenant)), 0)
	harness.Equal(t, "item", rowOfItem(t, itemID), row)
	harness.AssertUnchanged(t, tenantID, before)
}

func (f *queueSuite) abandoned(t *testing.T) {
	q := f.newQueue(t, "abandoned", 1)
	people := f.people(t, 2)
	first, second := people[0], people[1]
	held := harness.Deref(t, harness.NextItem(t, f.s, first.cred, q.tenant, q.id), "item")
	harness.Equal(t, "next while the only item is reserved", harness.NextItem(t, f.s, second.cred, q.tenant, q.id), nil)

	harness.EndReservations(t, q.id)
	f.assertLate(t, q, first, held.ID) // nobody has taken it yet
	taken := harness.Deref(t, harness.NextItem(t, f.s, second.cred, q.tenant, q.id), "item")
	harness.Equal(t, "item available again", [2]string{taken.ID, harness.Deref(t, taken.ClaimedBy, "claimedBy")},
		[2]string{held.ID, second.id})
	f.assertLate(t, q, first, held.ID)

	f.assertCompleted(t, q, second, held.ID)
	harness.Equal(t, "next after the completion", harness.NextItem(t, f.s, first.cred, q.tenant, q.id), nil)
}

// completed is the answer of complete.
type completed struct {
	Item           harness.QueueItem `json:"item"`
	Scores         []score           `json:"scores"`
	CommentDropped bool              `json:"commentDropped"`
}

// assertCompleted completes the item and checks the answer, the rows and the reads.
func (f *queueSuite) assertCompleted(t *testing.T, q queue, by person, itemID string) {
	t.Helper()
	got := harness.OK[completed](t, harness.API(t, f.s, by.cred, http.MethodPost, q.route()+"/items/"+itemID+"/complete", completion(q)))
	harness.Equal(t, "item", [3]string{got.Item.ID, got.Item.Status, harness.Deref(t, got.Item.CompletedBy, "completedBy")},
		[3]string{itemID, "done", by.id})
	harness.ParseTime(t, harness.Deref(t, got.Item.CompletedAt, "completedAt"))
	harness.Equal(t, "commentDropped", got.CommentDropped, false)
	harness.Equal(t, "scores of the answer", len(got.Scores), 3)
	for _, s := range got.Scores {
		harness.Equal(t, "source, author and trace", [3]string{s.Source, s.Author, s.TraceID}, [3]string{"human", by.id, harness.TraceOf(1)})
	}

	row := rowOfItem(t, itemID)
	harness.Equal(t, "item row", [2]any{row.Status, row.Completed}, [2]any{"done", true})
	harness.Equal(t, "completed_by", harness.Deref(t, row.CompletedBy, "completed_by"), by.id)

	rows := scoreRows(t, q.tenant.EnvironmentID)
	harness.Equal(t, "score rows", len(rows), 3)
	of := func(fieldID string) scoreRow {
		return harness.Find(t, rows, "row of field "+fieldID, func(r scoreRow) bool { return r.ConfigID == fieldID })
	}
	for _, r := range rows {
		harness.Equal(t, "row source, author and trace", [3]string{r.Source, r.AuthorKey, r.TraceID}, [3]string{"human", by.id, harness.TraceOf(1)})
	}
	harness.Equal(t, "rating", harness.Deref(t, of(q.rating).ValueNum, "value_num"), 1.0)
	harness.Equal(t, "correctness", harness.Deref(t, of(q.correctness).ValueNum, "value_num"), 0.7)
	harness.Equal(t, "comment", harness.Deref(t, of(q.correctness).Comment, "comment"), "close")
	harness.Equal(t, "remark", harness.Deref(t, of(q.remark).ValueText, "value_text"), "checked by hand")

	listed := harness.OK[harness.Page[harness.QueueItem]](t, harness.Get(t, f.s, by.cred, q.route()+"/items?status=done")).Items
	read := harness.Only(t, listed, "done items")
	harness.Equal(t, "item read back", [3]string{read.ID, read.Status, harness.Deref(t, read.CompletedBy, "completedBy")},
		[3]string{itemID, "done", by.id})
	queues := harness.OK[[]struct {
		ID     string
		Counts struct{ Pending, Done, Skipped int }
	}](t, harness.Get(t, f.s, by.cred, harness.QueuesRoute(q.tenant)))
	only := harness.Only(t, queues, "queues")
	harness.Equal(t, "counts", [3]int{only.Counts.Pending, only.Counts.Done, only.Counts.Skipped}, [3]int{0, 1, 0})
	stored := harness.ListScores(t, f.s, by.cred, q.tenant)
	harness.Equal(t, "scores read back", len(harness.Select(stored, func(s harness.Score) bool { return s.Author == by.id })), 3)
}

// a queue goes with its items, never with the scores given from it; only who configures scores may delete it
func (f *queueSuite) deleteKeepsScores(t *testing.T) {
	q := f.newQueue(t, "deleted", 1)
	member := f.people(t, 1)[0]
	held := harness.Deref(t, harness.NextItem(t, f.s, member.cred, q.tenant, q.id), "item")
	f.assertCompleted(t, q, member, held.ID)
	rows, listed := scoreRows(t, q.tenant.EnvironmentID), harness.ListScores(t, f.s, f.owner(), q.tenant)

	before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
	harness.AssertCode(t, harness.API(t, f.s, member.cred, http.MethodDelete, q.route(), nil), http.StatusForbidden, "FORBIDDEN")
	harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)

	r := harness.API(t, f.s, f.owner(), http.MethodDelete, q.route(), nil)
	if r.Status/100 != 2 {
		t.Fatalf("delete the queue: status %d: %s", r.Status, r.Body)
	}
	harness.Equal(t, "queue rows", harness.One[int](t, `select count(*)::int from annotation_queue where id = $1`, q.id), 0)
	harness.Equal(t, "item rows", len(harness.QueuedTraces(t, q.id)), 0)
	harness.Equal(t, "score rows", scoreRows(t, q.tenant.EnvironmentID), rows)
	harness.Equal(t, "queues read back", len(harness.OK[[]struct{ ID string }](t,
		harness.Get(t, f.s, f.owner(), harness.QueuesRoute(q.tenant)))), 0)
	harness.AssertCode(t, harness.Get(t, f.s, f.owner(), q.route()+"/items"), http.StatusNotFound, "NOT_FOUND")
	harness.Equal(t, "scores read back", harness.ListScores(t, f.s, f.owner(), q.tenant), listed)
}

// queueConversation is a conversation of a queue as the API returns it.
type queueConversation struct {
	ID              string              `json:"id"`
	ConversationRef *string             `json:"conversationRef"`
	HeldBy          *string             `json:"heldBy"`
	Pending         int                 `json:"pending"`
	Done            int                 `json:"done"`
	Skipped         int                 `json:"skipped"`
	Turns           []harness.QueueItem `json:"turns"`
}

type taken struct {
	Conversation queueConversation `json:"conversation"`
	Reserved     bool              `json:"reserved"`
}

// conversationItem is what the database holds of one turn of a queue.
type conversationItem struct {
	TraceID     string  `db:"trace_id"`
	Status      string  `db:"status"`
	ClaimedBy   *string `db:"claimed_by"`
	CompletedBy *string `db:"completed_by"`
}

func conversationItems(t *testing.T, queueID string) []conversationItem {
	t.Helper()
	return harness.Rows[conversationItem](t, `select trace_id, status, claimed_by, completed_by from annotation_queue_item
		where queue_id = $1 order by trace_id`, queueID)
}

// newConversationQueue queues one conversation of three turns and returns it with its ref.
func (f *queueSuite) newConversationQueue(t *testing.T) (queue, string) {
	t.Helper()
	q := queue{tenant: harness.SeedProject(t, f.w.A.Tenant, "conversation-queue")}
	q.rating = f.create(t, f.owner(), q.tenant.ProjectID, map[string]any{"name": "rating", "valueType": "like"}).ID
	f.create(t, f.owner(), q.tenant.ProjectID, map[string]any{"name": "resolved", "valueType": "like", "appliesTo": "conversation"})
	for n := 1; n <= 3; n++ {
		harness.IngestOK(t, f.s, q.tenant.Secret, harness.ConversationTurn(n, "queued-session", "carol"))
	}
	ref := harness.ConversationRefOf(t, f.s, f.owner(), q.tenant, "queued-session", 3)
	q.id = harness.CreateQueue(t, f.s, f.owner(), q.tenant, "conversations", q.rating)
	harness.AddToQueue(t, f.s, f.owner(), q.tenant, q.id, harness.TraceOf(1), harness.TraceOf(2), harness.TraceOf(3))
	return q, ref
}

func (f *queueSuite) listConversations(t *testing.T, cred harness.Credential, q queue) []queueConversation {
	t.Helper()
	return harness.OK[harness.Page[queueConversation]](t, harness.Get(t, f.s, cred, q.route()+"/conversations")).Items
}

func (f *queueSuite) conversations(t *testing.T) {
	q, ref := f.newConversationQueue(t)
	people := f.people(t, 8)
	listed := harness.Only(t, f.listConversations(t, people[0].cred, q), "conversations of the queue")
	harness.Equal(t, "conversation and turns", [2]any{harness.Deref(t, listed.ConversationRef, "conversationRef"), listed.Pending},
		[2]any{ref, 3})
	route := q.route() + "/conversations/" + listed.ID

	holder := f.takeAtOnce(t, q, route, people)
	f.scoreAsHolder(t, q, ref, holder)
	f.assertFinished(t, q, route, holder)
}

// takeAtOnce takes the conversation as each person at the same time: one of them holds all its turns, and returns.
func (f *queueSuite) takeAtOnce(t *testing.T, q queue, route string, people []person) person {
	t.Helper()
	creds := harness.Pluck(people, func(p person) harness.Credential { return p.cred })
	var holders []person
	for i, r := range harness.APIAsEach(t, f.s, creds, http.MethodPost, route+"/take") {
		if harness.OK[taken](t, r).Reserved {
			holders = append(holders, people[i])
		}
	}
	holder := harness.Only(t, holders, "people who reserved the conversation")
	for _, item := range conversationItems(t, q.id) {
		harness.Equal(t, "claimed_by of "+item.TraceID, harness.Deref(t, item.ClaimedBy, "claimed_by"), holder.id)
	}
	other := harness.Find(t, people, "another person", func(p person) bool { return p.id != holder.id })
	before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
	got := harness.OK[taken](t, harness.API(t, f.s, other.cred, http.MethodPost, route+"/take", nil))
	harness.Equal(t, "reserved for another person", got.Reserved, false)
	harness.Equal(t, "heldBy", harness.Deref(t, got.Conversation.HeldBy, "heldBy"), holder.id)
	harness.AssertCode(t, harness.API(t, f.s, other.cred, http.MethodPost, route+"/complete", nil), http.StatusConflict, "CONFLICT")
	harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
	return holder
}

// scoreAsHolder scores the first turn and the whole conversation, which does not make a turn done.
func (f *queueSuite) scoreAsHolder(t *testing.T, q queue, ref string, holder person) {
	t.Helper()
	scores := harness.ProjectsPath + "/" + q.tenant.ProjectID + "/environments/" + q.tenant.EnvironmentID + "/scores"
	for _, body := range []map[string]any{
		{"traceId": harness.TraceOf(1), "scores": []any{map[string]any{"field": "rating", "like": true}}},
		{"conversationRef": ref, "scores": []any{map[string]any{"field": "resolved", "like": true}}},
	} {
		harness.API(t, f.s, holder.cred, http.MethodPost, scores, body).RequireStatus(t, http.StatusOK)
	}
}

func (f *queueSuite) assertFinished(t *testing.T, q queue, route string, holder person) {
	t.Helper()
	got := harness.OK[queueConversation](t, harness.API(t, f.s, holder.cred, http.MethodPost, route+"/complete", nil))
	harness.Equal(t, "pending, done and skipped", [3]int{got.Pending, got.Done, got.Skipped}, [3]int{0, 1, 2})

	rows := conversationItems(t, q.id)
	harness.Equal(t, "turns", harness.Pluck(rows, func(r conversationItem) [2]string { return [2]string{r.TraceID, r.Status} }),
		[][2]string{{harness.TraceOf(1), "done"}, {harness.TraceOf(2), "skipped"}, {harness.TraceOf(3), "skipped"}})
	harness.Equal(t, "completed_by of the scored turn", harness.Deref(t, rows[0].CompletedBy, "completed_by"), holder.id)
	harness.Equal(t, "score rows", len(scoreRows(t, q.tenant.EnvironmentID)), 2)

	read := harness.Only(t, f.listConversations(t, holder.cred, q), "conversations read back")
	harness.Equal(t, "read back", [3]int{read.Pending, read.Done, read.Skipped}, [3]int{0, 1, 2})
}
