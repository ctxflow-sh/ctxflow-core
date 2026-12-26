//go:build integration

package semconv

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The ingest stores every value whole, and a long one apart from its row. Data stored before that keeps the rows of the old size limits: at most 64 KiB of
// a value inline and at most 512 KiB of values per span, the rest without a value, both marked truncated. A value under
// those limits is inline and whole. The API cannot create those rows any more, so the cases of old data write them with SQL
// over an ingested turn.

const (
	// oldValueCap is how many bytes of one value the old limit kept.
	oldValueCap = 64 << 10
	// splitOver is the size over which the ingest no longer keeps a text inline.
	splitOver = 1 << 10
)

// storeAsOld rewrites the rows of one value of the turn as the old ingest left them: one row with the first keep bytes of
// the value sent (no value when keep is 0), the size received and the truncated mark when not all of it is kept.
func (r ruleTurn) storeAsOld(t *testing.T, key, sent string, keep int) {
	t.Helper()
	var value *string
	if keep > 0 {
		// the cut never splits a character
		value = new(strings.ToValidUTF8(sent[:keep], ""))
	}
	rewritten := harness.Rows[string](t, `with old as (delete from span_text where environment_id = $1 and key = $2 returning *)
		insert into span_text (tenant_id, project_id, environment_id, seq, trace_id, span_id, started_at, location, position,
			key, value, bytes, truncated, received_at)
		select distinct on (location, position) tenant_id, project_id, environment_id, seq, trace_id, span_id, started_at,
			location, position, key, $3::text, $4::int, $5::boolean, received_at from old
		returning key`, r.tenant.EnvironmentID, key, value, len(sent), keep < len(sent))
	harness.Equal(t, "rows written as old data of "+key, rewritten, []string{key})
}

// textKey is the key of the row of a value: an event value is stored under the attribute key, alone or after the event
// name.
func (r ruleTurn) textKey(t *testing.T, event, attribute string) string {
	t.Helper()
	keys := harness.Rows[string](t, `select distinct key from span_text where environment_id = $1 and key = any($2)`,
		r.tenant.EnvironmentID, []string{attribute, event + "." + attribute})
	return harness.Only(t, keys, "key of the value "+attribute)
}

// rewriteAsOld rewrites every long attribute of a span (event "") or of an event, cut when over the old limit of a value,
// and says how many there were.
func (r ruleTurn) rewriteAsOld(t *testing.T, event string, attrs []harness.KeyValue) int {
	t.Helper()
	rewritten := 0
	for _, attr := range attrs {
		key, _ := attr["key"].(string)
		value, _ := attr["value"].(map[string]any)
		text, _ := value["stringValue"].(string)
		if len(text) <= splitOver {
			continue
		}
		if event != "" {
			key = r.textKey(t, event, key)
		}
		r.storeAsOld(t, key, text, min(len(text), oldValueCap))
		rewritten++
	}
	return rewritten
}

// oldTurn is recentTurn stored as old data: every long value is inline, cut when over the old limit of a value. There must
// be at least one.
func (f *dialectSuite) oldTurn(t *testing.T, attrs []harness.KeyValue, events []any) ruleTurn {
	t.Helper()
	r := f.recentTurn(t, attrs, events)
	rewritten := r.rewriteAsOld(t, "", attrs)
	for _, event := range events {
		e, _ := event.(map[string]any)
		name, _ := e["name"].(string)
		list, _ := e["attributes"].([]harness.KeyValue)
		rewritten += r.rewriteAsOld(t, name, list)
	}
	if rewritten == 0 {
		t.Fatal("no value is long: the case has no old data")
	}
	return r
}

// eachOldForm is eachForm over turns stored as old data.
func (f *dialectSuite) eachOldForm(t *testing.T, forms []inputForm, check func(*testing.T, ruleTurn)) {
	t.Helper()
	for _, form := range forms {
		t.Run(form.name, func(t *testing.T) {
			check(t, f.oldTurn(t, append([]harness.KeyValue{harness.Attribute("output.value", replied)}, form.attrs...), form.events))
		})
	}
}

// judgePreview is what GET of the preview of the judge gives for the turn: the prompt and why it would be skipped.
type judgePreview struct {
	Prompt, SkipReason *string
}

func (r ruleTurn) preview(t *testing.T) judgePreview {
	t.Helper()
	return r.previewBy(t, harness.NewJudge(t, r.f.s, r.cred, r.tenant, harness.NewFakeModel(t, nil)))
}

// previewBy is preview with the evaluator of a judge the tenant already has.
func (r ruleTurn) previewBy(t *testing.T, judge *harness.Judge) judgePreview {
	t.Helper()
	return harness.OK[judgePreview](t, harness.API(t, r.f.s, r.cred, http.MethodPost,
		harness.ProjectsPath+"/"+r.tenant.ProjectID+"/environments/"+r.tenant.EnvironmentID+"/evaluator-runs/preview",
		map[string]any{"evaluatorId": judge.EvaluatorID, "turnRef": r.ref}))
}

// longText is a text of size bytes that starts with its label.
func longText(label string, size int) string {
	return (label + " " + strings.Repeat("Some more words. ", size/17+1))[:size]
}

// assertOldText checks the state and the text of a value of Detail, without printing the text.
func assertOldText(t *testing.T, what string, got fxValue, state, want string) {
	t.Helper()
	text := textOf(got)
	if got.State != state || text != want {
		t.Errorf("AC 4 %s: state %q with %d bytes %.60q, want %q with %d bytes", what, got.State, len(text), text, state, len(want))
	}
}

// oldCutRowsSpendTheirStoredSize is AC 4: old cut rows spend the read budgets by what they store, not by what was
// received, so Detail, the chat and the judge still have the stored text of values whose received sizes pass the budgets.
func (f *dialectSuite) oldCutRowsSpendTheirStoredSize(t *testing.T) {
	for _, tc := range []struct{ name, question, answer string }{
		{"an input of 1 MiB and an output of 1.5 MiB", longText("QUESTION", 1<<20), longText("ANSWER", 3<<19)},
		{"an input of 3 MiB", longText("QUESTION", 3<<20), replied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := f.oldTurn(t, []harness.KeyValue{harness.Attribute("input.value", tc.question), harness.Attribute("output.value", tc.answer)}, nil)
			question, answer, answerState := tc.question[:oldValueCap], tc.answer, "stored"
			if len(answer) > oldValueCap {
				answer, answerState = answer[:oldValueCap], "truncated"
			}
			detail := r.detail(t, false)
			assertOldText(t, "question of Detail", detail.Prompt, "truncated", question)
			assertOldText(t, "answer of Detail", detail.Answer, answerState, answer)
			chat := r.chat(t)
			for what, got := range map[string]struct {
				value       ruleValue
				state, text string
			}{"question": {chat.Question, "truncated", question}, "answer": {chat.Answer, answerState, answer}} {
				shown := strings.TrimSuffix(got.value.text(), "\u2026")
				if got.value.State != got.state || shown == "" || !strings.HasPrefix(got.text, shown) {
					t.Errorf("AC 4 %s of the chat: state %q, %.60q, want %q and the start of the stored text", what, got.value.State, shown, got.state)
				}
			}
			// as before the change: a turn with a cut text is not judged and has no prompt
			preview := r.preview(t)
			harness.Equal(t, "AC 4 skip reason of the judge", harness.Deref(t, preview.SkipReason, "skip reason"), "text_cut")
			harness.Equal(t, "AC 4 prompt of the judge", preview.Prompt, nil)
		})
	}
}

// oldWholeRowsReadTheSame is AC 4 for an old row over 1 KiB that was not cut: inline and whole.
func (f *dialectSuite) oldWholeRowsReadTheSame(t *testing.T) {
	question, answer := strings.TrimSpace(longText("QUESTION", 5000)), strings.TrimSpace(longText("ANSWER", 5000))
	list := func(role, text string) string {
		return `[{"role":"` + role + `","parts":[{"type":"text","content":"` + text + `"}]}]`
	}
	for _, tc := range []struct{ name, inputKey, input, outputKey, output string }{
		{"plain texts", "input.value", question, "output.value", answer},
		{"message lists", "gen_ai.input.messages", list("user", question), "gen_ai.output.messages", list("assistant", answer)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := f.oldTurn(t, []harness.KeyValue{harness.Attribute(tc.inputKey, tc.input), harness.Attribute(tc.outputKey, tc.output)}, nil)
			detail := r.detail(t, false)
			assertOldText(t, "question of Detail", detail.Prompt, "stored", question)
			assertOldText(t, "answer of Detail", detail.Answer, "stored", answer)
			original := r.detail(t, true)
			assertOldText(t, "question of Show original", original.Prompt, "stored", tc.input)
			assertOldText(t, "answer of Show original", original.Answer, "stored", tc.output)
			chat := r.chat(t)
			harness.Equal(t, "AC 4 question and answer of the chat", [2]string{chat.Question.text(), chat.Answer.text()}, [2]string{question, answer})
			listed := strings.TrimSuffix(r.listedQuestion(t), "\u2026")
			if listed == "" || !strings.HasPrefix(question, listed) {
				t.Errorf("AC 4 the questions list does not show the start of the question: %.60q", listed)
			}
			sent := r.judged(t)
			harness.Equal(t, "AC 4 question and answer of the judge", [2][]string{sent.questions, sent.answers}, [2][]string{{question}, {answer}})
		})
	}
}
