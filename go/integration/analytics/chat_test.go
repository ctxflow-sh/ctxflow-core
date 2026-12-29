//go:build integration

package analytics

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type chatText struct {
	State string  `json:"state"`
	Text  *string `json:"text"`
}

type chatPage struct {
	ConversationRef *string `json:"conversationRef"`
	TurnCount       int     `json:"turnCount"`
	PrevCursor      *string `json:"prevCursor"`
	NextCursor      *string `json:"nextCursor"`
	Turns           []struct {
		TraceID  string   `json:"traceId"`
		Question chatText `json:"question"`
		Answer   chatText `json:"answer"`
		Scores   []struct {
			Author string `json:"author"`
			Source string `json:"source"`
		} `json:"scores"`
	} `json:"turns"`
}

type chatSuite struct {
	s      *harness.Server
	w      *harness.World
	tenant harness.Tenant
	ref    string
}

const chatTurns = 5

func TestChat(t *testing.T) {
	t.Parallel()
	s := harness.StartServer(t)
	c := &chatSuite{s: s, w: harness.SeedWorld(t, s)}
	c.tenant = harness.SeedProject(t, c.w.A.Tenant, "chat")
	for n := 1; n <= chatTurns; n++ {
		harness.IngestOK(t, s, c.tenant.Secret, harness.ConversationTurn(n, "chat-session", "frank"))
	}
	c.ref = harness.ConversationRefOf(t, s, c.w.A.As(harness.RoleOwner), c.tenant, "chat-session", chatTurns)
	t.Run("a conversation is read page by page, oldest turn first", c.pages)
	t.Run("ownScores returns no score of others", c.ownScores)
}

func (c *chatSuite) read(t *testing.T, cred harness.Credential, query url.Values) chatPage {
	t.Helper()
	query.Set("conversationRef", c.ref)
	return harness.OK[chatPage](t, harness.Get(t, c.s, cred, c.tenant.API()+"/chat?"+query.Encode()))
}

// assertTurns checks that the page holds the turns first to last with their texts.
func assertTurns(t *testing.T, page chatPage, first, last int) {
	t.Helper()
	harness.Equal(t, "turns of the page", len(page.Turns), last-first+1)
	for i, turn := range page.Turns {
		n := first + i
		harness.Equal(t, "trace, question and answer", [3]string{
			turn.TraceID, harness.Deref(t, turn.Question.Text, "question"), harness.Deref(t, turn.Answer.Text, "answer"),
		}, [3]string{harness.TraceOf(n), harness.Question(n), harness.Answer(n)})
	}
}

func (c *chatSuite) pages(t *testing.T) {
	cred := c.w.A.As(harness.RoleViewer)
	first := c.read(t, cred, url.Values{"limit": {"2"}})
	harness.Equal(t, "conversation and turns", [2]any{harness.Deref(t, first.ConversationRef, "conversationRef"), first.TurnCount},
		[2]any{c.ref, chatTurns})
	harness.Equal(t, "no page before the first", first.PrevCursor, nil)
	assertTurns(t, first, 1, 2)

	second := c.read(t, cred, url.Values{"limit": {"2"}, "cursor": {harness.Deref(t, first.NextCursor, "nextCursor")}})
	assertTurns(t, second, 3, 4)
	last := c.read(t, cred, url.Values{"limit": {"2"}, "cursor": {harness.Deref(t, second.NextCursor, "nextCursor")}})
	assertTurns(t, last, 5, 5)
	harness.Equal(t, "no page after the last", last.NextCursor, nil)
	back := c.read(t, cred, url.Values{"limit": {"2"}, "cursor": {harness.Deref(t, second.PrevCursor, "prevCursor")}})
	assertTurns(t, back, 1, 2)
}

// authors are the authors of the scores of the first turn of the page.
func authors(t *testing.T, page chatPage) []string {
	t.Helper()
	var out []string
	for _, s := range harness.First(t, page.Turns, "turns").Scores {
		out = append(out, s.Author)
	}
	return out
}

func (c *chatSuite) ownScores(t *testing.T) {
	owner, member := c.w.A.As(harness.RoleOwner), c.w.A.As(harness.RoleMember)
	key := harness.Bearer(c.w.A.ServiceKeys[harness.RoleAdmin].Secret)
	project := harness.ProjectsPath + "/" + c.tenant.ProjectID
	harness.API(t, c.s, owner, http.MethodPost, project+"/score-configs",
		map[string]any{"name": "rating", "valueType": "like"}).RequireStatus(t, http.StatusOK)
	for _, cred := range []harness.Credential{owner, member, key} {
		harness.API(t, c.s, cred, http.MethodPost, project+"/environments/"+c.tenant.EnvironmentID+"/scores", map[string]any{
			"traceId": harness.TraceOf(1), "scores": []any{map[string]any{"field": "rating", "like": true}},
		}).RequireStatus(t, http.StatusOK)
	}
	before := harness.SnapshotTenant(t, c.tenant.TenantID)
	harness.Equal(t, "scores without the parameter", len(authors(t, c.read(t, owner, url.Values{}))), 3)
	own := url.Values{"ownScores": {"true"}}
	for _, role := range []harness.Role{harness.RoleOwner, harness.RoleMember} {
		harness.Equal(t, "own scores of the "+string(role), authors(t, c.read(t, c.w.A.As(role), own)), []string{c.w.A.UserIDs[role]})
	}
	harness.Equal(t, "own scores of a person who gave none", len(authors(t, c.read(t, c.w.A.As(harness.RoleViewer), own))), 0)
	harness.Equal(t, "own scores of a service key", len(authors(t, c.read(t, key, own))), 0)
	harness.AssertUnchanged(t, c.tenant.TenantID, before)
}
