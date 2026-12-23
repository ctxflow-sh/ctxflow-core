package harness

import (
	"net/http"
	"testing"
)

// QueueItem is an item of an annotation queue as the API returns it.
type QueueItem struct {
	ID           string   `json:"id"`
	TraceID      string   `json:"traceId"`
	TraceRef     string   `json:"traceRef"`
	Status       string   `json:"status"`
	AssignedTo   *string  `json:"assignedTo"`
	ClaimedBy    *string  `json:"claimedBy"`
	ClaimedUntil *string  `json:"claimedUntil"`
	CompletedBy  *string  `json:"completedBy"`
	CompletedAt  *string  `json:"completedAt"`
	CreatedAt    string   `json:"createdAt"`
	OtherSources []string `json:"otherSources"`
}

// QueuesRoute is the route of the annotation queues of the environment of tenant.
func QueuesRoute(tenant Tenant) string {
	return ProjectsPath + "/" + tenant.ProjectID + "/environments/" + tenant.EnvironmentID + "/annotation-queues"
}

// CreateQueue creates an annotation queue of the environment with the fields and returns its id.
func CreateQueue(t testing.TB, s *Server, cred Credential, tenant Tenant, name string, fieldIDs ...string) string {
	t.Helper()
	return OK[struct {
		ID string `json:"id"`
	}](t, API(t, s, cred, http.MethodPost, QueuesRoute(tenant), map[string]any{"name": name, "fieldIds": fieldIDs})).ID
}

// AddToQueue adds the turns of the traces to the queue and requires that each one is added.
func AddToQueue(t testing.TB, s *Server, cred Credential, tenant Tenant, queueID string, traceIDs ...string) {
	t.Helper()
	got := OK[struct {
		Added, AlreadyThere, LeftOut int
		More                         bool
	}](t, API(t, s, cred, http.MethodPost, QueuesRoute(tenant)+"/"+queueID+"/items", map[string]any{"traceIds": traceIDs}))
	Equal(t, "turns added, already there and left out", [3]int{got.Added, got.AlreadyThere, got.LeftOut}, [3]int{len(traceIDs), 0, 0})
}

// NextAnswer decodes the answer of next: the item the person holds now, or nil.
func NextAnswer(t testing.TB, r Resp) *QueueItem {
	t.Helper()
	return OK[struct {
		Item *QueueItem `json:"item"`
	}](t, r).Item
}

// NextItem takes the next item of the queue as the person of cred.
func NextItem(t testing.TB, s *Server, cred Credential, tenant Tenant, queueID string) *QueueItem {
	t.Helper()
	return NextAnswer(t, API(t, s, cred, http.MethodPost, QueuesRoute(tenant)+"/"+queueID+"/next", nil))
}

// EndReservations puts the end of every reservation of the queue in the past.
// SQL on purpose: a reservation lasts 10 minutes of the server clock and the API has no way to end it early.
func EndReservations(t testing.TB, queueID string) {
	t.Helper()
	Exec(t, `update annotation_queue_item set claimed_until = now() - interval '1 second'
		where queue_id = $1 and claimed_until is not null`, queueID)
}

// QueuedTraces lists the trace ids of the items of the queue in the database, in order.
func QueuedTraces(t testing.TB, queueID string) []string {
	t.Helper()
	return Rows[string](t, `select trace_id from annotation_queue_item where queue_id = $1 order by trace_id`, queueID)
}
