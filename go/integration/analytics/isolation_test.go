//go:build integration

package analytics

import (
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// isolationSuite is the read API of organization A over two fixtures, a and b, that are in different organizations.
type isolationSuite struct {
	s       *harness.Server
	a, b    harness.Tenant
	cookieA harness.Credential
}

// firstRef is the ref of the first conversation (a stable ref of its key) or turn (trace id and span id) of the
// environment of the tenant, read from the span rows the real ingest wrote.
func firstRef(t *testing.T, tenant harness.Tenant, kind string) string {
	t.Helper()
	if kind == "conversation" {
		key := harness.First(t, harness.Rows[string](t, `select conversation_key from span
			where environment_id = $1 and conversation_key is not null order by started_at, seq limit 1`, tenant.EnvironmentID),
			"conversation of "+tenant.TenantID)
		return harness.StableRef(tenant.EnvironmentID, key)
	}
	return harness.First(t, harness.Rows[string](t, `select trace_id || '-' || span_id from span
		where environment_id = $1 and turn_kind = 'agent' order by started_at, seq limit 1`, tenant.EnvironmentID),
		"turn of "+tenant.TenantID)
}

func TestReadAPITenantIsolation(t *testing.T) {
	s := harness.StartServer(t)
	i := &isolationSuite{s: s}
	i.a = harness.IngestFixture(t, s, "ctxobs", harness.IngestOptions{})
	// Another fixture: the turn ref is the natural key, so the same trace would exist in both.
	i.b = harness.IngestFixture(t, s, "ctxobs_sql", harness.IngestOptions{})
	i.cookieA = harness.Credential{Cookie: harness.SeedSession(t, i.a)}
	t.Run("answers 404 for a conversation and a turn of org B asked through the environment of org A", i.foreignIDs)
	t.Run("returns the data of org A on the same endpoints", i.ownData)
}

func (i *isolationSuite) foreignIDs(t *testing.T) {
	base := "/api/v1/environments/" + i.a.EnvironmentID
	for _, path := range []string{
		base + "/conversations/" + firstRef(t, i.b, "conversation") + "/turns",
		base + "/turns/" + firstRef(t, i.b, "turn"),
	} {
		if r := harness.Get(t, i.s, i.cookieA, path); r.Status != http.StatusNotFound {
			t.Errorf("GET %s -> %d, want 404: %s", path, r.Status, r.Body)
		}
	}
}

func (i *isolationSuite) ownData(t *testing.T) {
	base := "/api/v1/environments/" + i.a.EnvironmentID
	convA, convB, turnA := firstRef(t, i.a, "conversation"), firstRef(t, i.b, "conversation"), firstRef(t, i.a, "turn")

	conversations := harness.GetJSON[page[struct{ ID string }]](t, i.s, i.cookieA, base+"/conversations?"+harness.Window+"&limit=100")
	ids := make([]string, len(conversations.Items))
	for k, c := range conversations.Items {
		ids[k] = c.ID
	}
	if len(ids) == 0 || !slices.Contains(ids, convA) || slices.Contains(ids, convB) {
		t.Errorf("conversations of A: %d, with its own %v and with the one of B %v", len(ids), slices.Contains(ids, convA), slices.Contains(ids, convB))
	}

	turns := harness.GetJSON[page[struct {
		ConversationRef string `json:"conversationRef"`
	}]](t, i.s, i.cookieA, base+"/conversations/"+convA+"/turns")
	if len(turns.Items) == 0 {
		t.Error("no turn in the conversation of A")
	}
	for _, turn := range turns.Items {
		harness.Equal(t, "conversation ref of a turn", turn.ConversationRef, convA)
	}

	detail := harness.GetJSON[struct{ ID string }](t, i.s, i.cookieA, base+"/turns/"+turnA)
	harness.Equal(t, "id of the turn", detail.ID, turnA)
	harness.Get(t, i.s, i.cookieA, base+"/capabilities").RequireStatus(t, http.StatusOK)

	metrics := harness.GetJSON[struct {
		EnvironmentID string      `json:"environmentId"`
		Metrics       []metricRow `json:"metrics"`
	}](t, i.s, i.cookieA, base+"/metrics?"+harness.Window)
	harness.Equal(t, "environment of the metrics", metrics.EnvironmentID, i.a.EnvironmentID)
	if !slices.ContainsFunc(metrics.Metrics, func(m metricRow) bool { return m.Status == "available" }) {
		t.Errorf("no metric is available: %+v", metrics.Metrics)
	}

	omissions := harness.GetJSON[page[struct{}]](t, i.s, i.cookieA, base+"/omissions?"+harness.Window+"&limit=100")
	if len(omissions.Items) == 0 {
		t.Error("no omission")
	}
	summary := harness.GetJSON[struct {
		Kinds []omissionKindRow `json:"kinds"`
	}](t, i.s, i.cookieA, base+"/omissions/summary?"+harness.Window)
	if !slices.ContainsFunc(summary.Kinds, func(k omissionKindRow) bool { return k.Count != nil && *k.Count > 0 }) {
		t.Errorf("no omission kind has a count: %+v", summary.Kinds)
	}

	i.ownCatalog(t)
}

// ownCatalog reads the catalog of project A: its documents and the chunks of the first one.
func (i *isolationSuite) ownCatalog(t *testing.T) {
	t.Helper()
	catalog := "/api/v1/projects/" + i.a.ProjectID + "/catalog"
	documents := harness.GetJSON[page[struct {
		SourceID *string `json:"sourceId"`
	}]](t, i.s, i.cookieA, catalog+"/documents")
	first := harness.First(t, documents.Items, "documents of the catalog")
	query := "unknownSource=true"
	if first.SourceID != nil {
		query = "source=" + url.QueryEscape(*first.SourceID)
	}
	chunks := harness.GetJSON[page[struct{}]](t, i.s, i.cookieA, catalog+"/chunks?"+query)
	if len(chunks.Items) == 0 {
		t.Errorf("no chunk for %s", query)
	}
}
