//go:build integration

package erasure

import (
	"net/http"
	"slices"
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

// bulkTurns is one request with the turns of the traces first to first+count-1, each with the same message list.
func (f *eraseSuite) bulkTurns(first, count int, user, input string) map[string]any {
	spans := make([]harness.OTLPSpan, count)
	for i := range spans {
		spans[i] = f.span(first+i, traceSpan{n: 1, name: "agent", attrs: []harness.KeyValue{
			harness.Attribute("openinference.span.kind", "AGENT"), harness.Attribute("user.id", user),
			harness.Attribute("session.id", "conv-"+user), harness.Attribute("gen_ai.input.messages", input),
		}})
	}
	return harness.ExportRequest(harness.ExportOptions{Spans: spans})
}

// watchTextDeletes records the span_text rows of the tenant that each transaction deletes from now on, and returns a
// reader of the counts. A step of a job is one transaction, and no read or audit row shows the steps: a trigger of the
// test does, on the database of this package, and it is dropped with the case.
func watchTextDeletes(t *testing.T, tenantID string) func() []int {
	t.Helper()
	harness.Exec(t, `create table it_text_delete (tx bigint, tenant_id text)`)
	harness.Exec(t, `create function it_record_text_delete() returns trigger language plpgsql security definer as $$
		begin insert into public.it_text_delete values (txid_current(), old.tenant_id); return old; end $$`)
	harness.Exec(t, `create trigger it_text_delete after delete on span_text for each row
		execute function it_record_text_delete()`)
	t.Cleanup(func() {
		harness.Exec(t, `drop trigger it_text_delete on span_text`)
		harness.Exec(t, `drop function it_record_text_delete`)
		harness.Exec(t, `drop table it_text_delete`)
	})
	return func() []int {
		return harness.Rows[int](t, `select count(*)::int from it_text_delete where tenant_id = $1 group by tx order by tx`,
			tenantID)
	}
}

// contentsAcrossSteps is AC 1 for an erasure too big for one step: S and Q1 are referenced by so many rows of A that
// the rows go in several steps, and the finished erasure still leaves no content that only A used.
func (f *eraseSuite) contentsAcrossSteps(t *testing.T) {
	const requests, turnsPerRequest, repeats = 5, 500, 4
	const turns = requests * turnsPerRequest
	tenant, cookie := harness.SeedOwnedTenant(t, "erase-contents-steps")
	cred := harness.Credential{Cookie: cookie}
	env := tenant.EnvironmentID
	userA, userB := f.user("steps-a"), f.user("steps-b")
	system := harness.ChatMessage(t, "system", "Shared instructions of the steps case "+f.suffix)
	q1 := harness.ChatMessage(t, "user", "Private question of A, sent many times "+f.suffix)
	q2 := harness.ChatMessage(t, "user", "Question of B of the steps case "+f.suffix)

	// A: 2,500 traces, one row each, whose list holds S and Q1 four times each: more rows than one step takes. They go
	// in several requests, each below the limit of messages per request.
	inputA := harness.MessageList(slices.Repeat([]string{system, q1}, repeats)...)
	for i := range requests {
		harness.IngestOK(t, f.s, tenant.Secret, f.bulkTurns(1000+i*turnsPerRequest, turnsPerRequest, userA, inputA))
	}
	// TraceOf pads with the hex digit a: this number is not one of the traces of A under another name.
	const traceB = 100_000
	harness.IngestOK(t, f.s, tenant.Secret,
		f.contentBody(contentTurn{trace: traceB, user: userB, input: harness.MessageList(system, q2), answer: "answer of B"}))
	rowsOfA := func() int {
		return harness.One[int](t, `select count(*)::int from span_text where environment_id = $1 and trace_id <> $2`,
			env, harness.TraceOf(traceB))
	}
	harness.Equal(t, "rows of A before", rowsOfA(), turns)
	harness.Equal(t, "contents before", harness.StoredContents(t, env), harness.Sorted(system, q1, q2))

	textDeletes := watchTextDeletes(t, tenant.TenantID)
	f.act(t, cred, tenant.ProjectID, "erase", userA).RequireStatus(t, http.StatusOK)
	ageErasures(t, tenant.TenantID, userA)
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool { return erasuresDone(t, tenant.TenantID) == 1 }, 100)

	// The case holds only if the erasure really deleted the text rows in more than one step (transaction).
	deletes := textDeletes()
	if len(deletes) < 2 {
		t.Fatalf("the text rows went in %d transactions (rows per transaction %v), want at least 2", len(deletes), deletes)
	}
	t.Logf("rows per transaction: %v", deletes)

	harness.Equal(t, "AC 1 rows of A", rowsOfA(), 0)
	harness.Equal(t, "AC 1 contents after A: Q1 goes, S and Q2 stay", harness.StoredContents(t, env), harness.Sorted(system, q2))
	harness.Equal(t, "AC 1 contents that no row uses", harness.UnreferencedContents(t, env), 0)
	state, text := f.shownPrompt(t, cred, tenant, traceB)
	harness.Equal(t, "AC 1 read of B", [2]string{state, text}, [2]string{"stored", harness.MessageList(system, q2)})
}
