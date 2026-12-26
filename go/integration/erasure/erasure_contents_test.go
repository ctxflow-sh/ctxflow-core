//go:build integration

package erasure

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// contentTurn is the turn of an end user: the message list of its model input and a short answer, which is stored
// inline in its row.
type contentTurn struct {
	trace               int
	user, input, answer string
	plain               string // a long plain text, stored as one content; empty for none
}

func (f *eraseSuite) contentBody(c contentTurn) map[string]any {
	attrs := []harness.KeyValue{
		harness.Attribute("openinference.span.kind", "AGENT"), harness.Attribute("user.id", c.user),
		harness.Attribute("session.id", "conv-"+c.user), harness.Attribute("gen_ai.input.messages", c.input),
		harness.Attribute("output.value", c.answer),
	}
	if c.plain != "" {
		attrs = append(attrs, harness.Attribute("input.value", c.plain))
	}
	return f.traceBody("erase-contents", "it.erasure.contents", c.trace, traceSpan{n: 1, attrs: attrs})
}

// shownPrompt reads the text of the turn of a trace with "Show original" and returns the prompt and its state.
func (f *eraseSuite) shownPrompt(t *testing.T, cred harness.Credential, tenant harness.Tenant, trace int) (state, text string) {
	t.Helper()
	ref := harness.TraceOf(trace) + "-" + harness.SpanOf(trace*100+1)
	body := harness.OK[struct {
		Prompt struct {
			State string
			Text  *string
		}
	}](t, harness.Get(t, f.s, cred, tenant.API()+"/turns/"+ref+"/text?original=true"))
	return body.Prompt.State, harness.Deref(t, body.Prompt.Text, "prompt")
}

// eraseNow requests the erasure of the user, lets the grace period pass and runs the sweep until done erasures of the
// tenant are closed.
func (f *eraseSuite) eraseNow(t *testing.T, cred harness.Credential, tenant harness.Tenant, user string, done int) {
	t.Helper()
	f.act(t, cred, tenant.ProjectID, "erase", user).RequireStatus(t, http.StatusOK)
	ageErasures(t, tenant.TenantID, user)
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool { return erasuresDone(t, tenant.TenantID) == done }, 0)
}

// sharedContents is AC 1 of the content lifecycle: a content shared by two end users stays until the last of them is
// erased, and a content only the erased user used goes with the erasure. AC 4: inline rows are erased as before.
func (f *eraseSuite) sharedContents(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "erase-contents")
	cred := harness.Credential{Cookie: cookie}
	other := harness.SeedEnvironment(t, tenant, "erase-contents-other")
	userA, userB, userC := f.user("shared-a"), f.user("shared-b"), f.user("shared-c")

	system := harness.ChatMessage(t, "system", "Shared instructions "+f.suffix+". "+strings.Repeat("Answer with care. ", 300))
	q1 := harness.ChatMessage(t, "user", "Private question of A "+f.suffix)
	q2 := harness.ChatMessage(t, "user", "Question of B "+f.suffix)
	plainA := "Private long note of A " + f.suffix + ". " + strings.Repeat("A private line. ", 100)
	answerA, answerB := "Inline answer of A "+f.suffix, "Inline answer of B "+f.suffix

	harness.IngestAll(t, f.s, tenant.Secret,
		f.contentBody(contentTurn{trace: 1, user: userA, input: harness.MessageList(system, q1), answer: answerA, plain: plainA}),
		f.contentBody(contentTurn{trace: 2, user: userB, input: harness.MessageList(system, q2), answer: answerB}))
	// Another environment of the project holds its own copy of the shared content, used by a third user.
	harness.IngestAll(t, f.s, other.Secret,
		f.contentBody(contentTurn{trace: 3, user: userC, input: harness.MessageList(system), answer: "answer of C"}))

	harness.Equal(t, "contents before", harness.StoredContents(t, tenant.EnvironmentID), harness.Sorted(system, q1, q2, plainA))
	otherBefore := harness.StoredContents(t, other.EnvironmentID)
	harness.Equal(t, "contents of the other environment", otherBefore, []string{system})

	f.eraseNow(t, cred, tenant, userA, 1)

	env := tenant.EnvironmentID
	harness.Equal(t, "AC 1 text rows of A", traceRows(t, "span_text", env, harness.TraceOf(1)), 0)
	harness.Equal(t, "AC 1 contents after A: Q1 and the note of A go, S and Q2 stay",
		harness.StoredContents(t, env), harness.Sorted(system, q2))
	harness.Equal(t, "AC 1 contents that no row uses after A", harness.UnreferencedContents(t, env), 0)
	for what, private := range map[string]string{"question": "Private question of A " + f.suffix, "note": plainA, "answer": answerA} {
		harness.Equal(t, "AC 1 tables that hold the "+what+" of A", harness.TablesMentioning(t, private), []string(nil))
	}
	state, text := f.shownPrompt(t, cred, tenant, 2)
	harness.Equal(t, "AC 1 read of B: the shared content whole", [2]string{state, text}, [2]string{"stored", harness.MessageList(system, q2)})
	harness.Equal(t, "AC 4 inline rows of B", harness.One[int](t,
		`select count(*)::int from span_text where environment_id = $1 and value = $2`, env, answerB), 1)
	harness.Equal(t, "other environment after A", harness.StoredContents(t, other.EnvironmentID), otherBefore)

	f.eraseNow(t, cred, tenant, userB, 2)

	harness.Equal(t, "AC 1 text rows after B", traceRows(t, "span_text", env, harness.TraceOf(1), harness.TraceOf(2)), 0)
	harness.Equal(t, "AC 1 contents after B", harness.StoredContents(t, env), []string{})
	harness.Equal(t, "other environment after B", harness.StoredContents(t, other.EnvironmentID), otherBefore)
}
