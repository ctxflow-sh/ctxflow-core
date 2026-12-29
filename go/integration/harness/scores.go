package harness

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"
)

// Score is a score as the API returns it, with what the lifecycle cases (erase, expire, purge, export) read.
type Score struct {
	ID      string `json:"id"`
	TraceID string `json:"traceId"`
	// ConversationRef is set, and TraceID empty, for a score of a whole conversation.
	ConversationRef *string  `json:"conversationRef"`
	Field           string   `json:"field"`
	Number          *float64 `json:"number"`
	Like            *bool    `json:"like"`
	Text            *string  `json:"text"`
	Comment         *string  `json:"comment"`
	TextExpired     bool     `json:"textExpired"`
	Source          string   `json:"source"`
	Author          string   `json:"author"`
	CreatedAt       string   `json:"createdAt"`
	SupersededAt    *string  `json:"supersededAt"`
}

// ScoreCount is the count of the current scores of a field and source in the summary.
type ScoreCount struct {
	Field  string `json:"field"`
	Source string `json:"source"`
	Count  int    `json:"count"`
}

// ScoreRow is a row of the score table, without its time columns but for the two marks.
type ScoreRow struct {
	ID string `db:"id"`
	// TraceID is empty, and ConversationRef set, for a score of a whole conversation.
	TraceID         string   `db:"trace_id"`
	ConversationRef string   `db:"conversation_ref"`
	ValueNum        *float64 `db:"value_num"`
	ValueText       *string  `db:"value_text"`
	Comment         *string  `db:"comment"`
	Source          string   `db:"source"`
	AuthorKey       string   `db:"author_key"`
	TextExpiredAt   *string  `db:"text_expired_at"`
	SupersededAt    *string  `db:"superseded_at"`
}

// ScoreEntry is an entry of POST /v1/scores for the field on the trace; more adds its value and other members.
func ScoreEntry(traceID, field string, more map[string]any) map[string]any {
	out := map[string]any{"traceId": traceID, "field": field}
	maps.Copy(out, more)
	return out
}

// SendScores writes the entries with an ingest key, as the application does, and requires that all are accepted.
func SendScores(t testing.TB, s *Server, secret string, entries ...map[string]any) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"scores": entries})
	if err != nil {
		t.Fatalf("encode scores: %v", err)
	}
	r := Raw(t, s, http.MethodPost, "/v1/scores",
		map[string]string{"Authorization": "Bearer " + secret, "Content-Type": "application/json"}, body)
	r.RequireStatus(t, http.StatusOK)
	got := Decode[struct {
		Accepted int   `json:"accepted"`
		Errors   []any `json:"errors"`
	}](t, r)
	if got.Accepted != len(entries) || len(got.Errors) != 0 {
		t.Fatalf("accepted %d of %d: %s", got.Accepted, len(entries), r.Body)
	}
}

func scoresRoute(tenant Tenant) string {
	return ProjectsPath + "/" + tenant.ProjectID + "/environments/" + tenant.EnvironmentID + "/scores"
}

// ListScores lists the current scores of the environment of tenant.
func ListScores(t testing.TB, s *Server, cred Credential, tenant Tenant) []Score {
	t.Helper()
	return OK[Page[Score]](t, Get(t, s, cred, scoresRoute(tenant)+"?limit=100")).Items
}

// ScoreHistory lists the current and replaced scores of a trace of the environment of tenant.
func ScoreHistory(t testing.TB, s *Server, cred Credential, tenant Tenant, traceID string) []Score {
	t.Helper()
	query := url.Values{"includeHistory": {"true"}, "traceId": {traceID}, "limit": {"100"}}
	return OK[Page[Score]](t, Get(t, s, cred, scoresRoute(tenant)+"?"+query.Encode())).Items
}

// ScoreSummary is the count of current scores per field and source of the environment of tenant.
func ScoreSummary(t testing.TB, s *Server, cred Credential, tenant Tenant) []ScoreCount {
	t.Helper()
	return OK[struct {
		Items []ScoreCount `json:"items"`
	}](t, Get(t, s, cred, scoresRoute(tenant)+"/summary")).Items
}

// ScoreRows reads every score row, current and replaced, of the environment of tenant.
func ScoreRows(t testing.TB, tenant Tenant) []ScoreRow {
	t.Helper()
	return Rows[ScoreRow](t, `select id, coalesce(trace_id, '') as trace_id, coalesce(conversation_ref, '') as conversation_ref, value_num, value_text, comment, source, author_key,
		text_expired_at::text as text_expired_at, superseded_at::text as superseded_at
		from score where environment_id = $1 order by id`, tenant.EnvironmentID)
}

// SeedProject adds a second project, with one environment and its ingest key, to the organization of tenant.
func SeedProject(t testing.TB, tenant Tenant, label string) Tenant {
	t.Helper()
	other := tenant
	other.ProjectID = uuid.NewString()
	Exec(t, `insert into project (id, tenant_id, name, slug) values ($1, $2, $3, $3)`, other.ProjectID, tenant.TenantID, label)
	return SeedEnvironment(t, other, label+"-env")
}
