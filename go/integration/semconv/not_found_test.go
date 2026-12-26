//go:build integration

package semconv

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// A turn with no question says so with the state not_found and a reason, the same in Detail, the chat, the questions
// list and the MCP tool getTurnText; the judge skips it.

const stateNotFound = "not_found"

// The reasons of a question that is not found.
const (
	reasonAnswered  = "answered"
	reasonNoPerson  = "no_person"
	reasonNoRole    = "no_role"
	reasonCutAfter  = "cut_after"
	reasonCutBefore = "cut_before"
)

// cutSkip is the skip reason of the judge for a question not found because old data was cut (cut_after, cut_before);
// every other reason of not_found skips with no_question.
const cutSkip = "text_cut"

// foundValue is what a surface says of the question of a turn.
type foundValue struct {
	State     string
	Reason    *string
	Text      *string
	KeptBytes *int
}

// listedState is the question of an answer of the questions list.
type listedState struct {
	Question      *string
	QuestionState *string
	Reason        *string
}

// read is the body of a GET under the environment of the turn.
func read[T any](t *testing.T, r ruleTurn, path string) T {
	t.Helper()
	return harness.OK[T](t, harness.Get(t, r.f.s, r.cred, r.tenant.API()+path))
}

func (r ruleTurn) promptOf(t *testing.T, original bool) foundValue {
	t.Helper()
	path := "/turns/" + r.ref + "/text"
	if original {
		path += "?original=true"
	}
	return read[struct{ Prompt foundValue }](t, r, path).Prompt
}

func (r ruleTurn) chatPrompt(t *testing.T) foundValue {
	t.Helper()
	turns := read[struct {
		Turns []struct{ Question foundValue }
	}](t, r, "/chat?traceId="+r.traceID).Turns
	return harness.Only(t, turns, "chat turn").Question
}

func (r ruleTurn) listed(t *testing.T) listedState {
	t.Helper()
	items := read[struct{ Items []listedState }](t, r, "/chat/scores?turnRef="+r.ref).Items
	return harness.Only(t, items, "question of the questions list")
}

// mcpPrompt is the question of the turn as the MCP tool getTurnText gives it to a viewer service key of the organization.
func (r ruleTurn) mcpPrompt(t *testing.T) foundValue {
	t.Helper()
	key := harness.OK[harness.MintedSecret](t, harness.API(t, r.f.s, r.cred, http.MethodPost, "/api/v1/organization/service-keys",
		map[string]any{"name": "mcp-" + harness.RandomToken(8), "role": harness.RoleViewer}))
	result := harness.CallTool(t, r.f.s, key.Secret, "getTurnText",
		map[string]string{"environmentId": r.tenant.EnvironmentID, "turnRef": r.ref})
	return harness.ToolJSON[struct{ Prompt foundValue }](t, result).Prompt
}

// deref is the string of p, "<absent>" when there is none.
func deref(p *string) string {
	if p == nil {
		return "<absent>"
	}
	return *p
}

// assertNotFound checks the question of the turn on every surface: the state not_found, one of the reasons given (the
// same everywhere), an empty text, and a judge that calls no model and skips the turn: with text_cut when the question
// was lost in a cut of old data, with no_question otherwise.
func (r ruleTurn) assertNotFound(t *testing.T, reasons ...string) {
	t.Helper()
	detail := r.promptOf(t, false)
	reason := deref(detail.Reason)
	if !slices.Contains(reasons, reason) {
		t.Errorf("AC 1 reason of the question in Detail: %q (state %q, %.80q), want one of %q", reason, detail.State, deref(detail.Text), reasons)
		reason = reasons[0]
	}
	for where, got := range map[string]foundValue{"Detail": detail, "the chat": r.chatPrompt(t), "MCP getTurnText": r.mcpPrompt(t)} {
		harness.Equal(t, "AC 1 state, reason and text of the question in "+where,
			[3]string{got.State, deref(got.Reason), deref(got.Text)}, [3]string{stateNotFound, reason, ""})
	}
	listed := r.listed(t)
	harness.Equal(t, "AC 1 question, questionState and reason in the questions list",
		[3]string{deref(listed.Question), deref(listed.QuestionState), deref(listed.Reason)}, [3]string{"", stateNotFound, reason})
	skip := "no_question"
	if reason == reasonCutAfter || reason == reasonCutBefore {
		skip = cutSkip
	}
	r.assertJudgeSkips(t, skip)
}

// assertJudgeSkips checks with one judge that a run calls no model and skips the turn with the reason, so no earlier
// question reaches the model, and that the preview says the same.
func (r ruleTurn) assertJudgeSkips(t *testing.T, skip string) {
	t.Helper()
	model := harness.NewFakeModel(t, harness.JudgeAnswer)
	judge := harness.NewJudge(t, r.f.s, r.cred, r.tenant, model)
	run := judge.Launch(t, map[string]any{}, 1)
	judge.Wait(t, run.ID, 60*time.Second)
	harness.Equal(t, "AC 2 model calls of the judge", len(model.Requests()), 0)
	item := harness.Only(t, judge.Items(t, run.ID), "item of the judge run")
	harness.Equal(t, "AC 2 status and skip reason of the judge", [2]string{item.Status, deref(item.Reason)}, [2]string{"skipped", skip})
	preview := r.previewBy(t, judge)
	harness.Equal(t, "AC 2 skip reason of the judge preview", deref(preview.SkipReason), skip)
}

// assertOriginalNotFound checks that "Show original" keeps the stored text, with the same state and reason.
func (r ruleTurn) assertOriginalNotFound(t *testing.T, reason, stored string) {
	t.Helper()
	got := r.promptOf(t, true)
	harness.Equal(t, "state and reason of Show original", [2]string{got.State, deref(got.Reason)}, [2]string{stateNotFound, reason})
	if text := deref(got.Text); text != stored {
		t.Errorf("Show original must keep the stored value: %d bytes %.80q, want %d bytes %.80q", len(text), text, len(stored), stored)
	}
}

// notFoundReasons is one turn for each reason of a question that is not found.
func (f *dialectSuite) notFoundReasons(t *testing.T) {
	const input = "gen_ai.input.messages"
	text := func(role, content string) string {
		return `{"role":"` + role + `","parts":[{"type":"text","content":"` + content + `"}]}`
	}
	call := `{"role":"assistant","parts":[{"type":"tool_call","name":"get_weather","id":"t1","arguments":{}}]}`
	for _, tc := range []struct{ name, reason, stored string }{
		{"the last person message has a model answer (decision 4)", reasonAnswered, "[" + text("user", personQ) + "," + text("assistant", modelA) + "]"},
		{"no person message", reasonNoPerson, "[" + text("system", "Be brief.") + "," + call + "," +
			`{"role":"tool","parts":[{"type":"tool_call_response","id":"t1","response":"x"}]}]`},
		{"a message with no role (decision 3)", reasonNoRole, `[{"parts":[{"type":"text","content":"` + personQ + `"}]}]`},
	} {
		t.Run(tc.reason+": "+tc.name, func(t *testing.T) {
			r := f.recentTurn(t, []harness.KeyValue{harness.Attribute(input, tc.stored), harness.Attribute("output.value", replied)}, nil)
			r.assertNotFound(t, tc.reason)
			r.assertOriginalNotFound(t, tc.reason, tc.stored)
			// nothing was cut, so no surface says a kept size
			for where, got := range map[string]foundValue{"Detail": r.promptOf(t, false), "the chat": r.chatPrompt(t)} {
				if got.KeptBytes != nil {
					t.Errorf("%s says %d kept bytes and nothing was cut", where, *got.KeptBytes)
				}
			}
		})
	}
	long := strings.Repeat("x", 70_000)
	for _, tc := range []struct{ name, reason, stored string }{
		// the question is whole and the old limit cut what follows it, after a call: a later question may be lost
		{"cut after the last person message", reasonCutAfter, "[" + text("user", personQ) + "," + call + "," +
			`{"role":"tool","parts":[{"type":"tool_call_response","id":"t1","response":"` + long + `"}]}]`},
		// the old limit cut the system prompt, and the question after it is lost
		{"cut before the question", reasonCutBefore, "[" + text("system", long) + "," + text("user", personQ) + "]"},
	} {
		t.Run(tc.reason+": old data "+tc.name, func(t *testing.T) {
			r := f.oldTurn(t, []harness.KeyValue{harness.Attribute(input, tc.stored), harness.Attribute("output.value", replied)}, nil)
			r.assertNotFound(t, tc.reason)
			r.assertOriginalNotFound(t, tc.reason, tc.stored[:oldValueCap])
			r.assertPromptSize(t, true)
		})
	}
}

// assertLostInCut checks a question that no kept message gives, because part of the input was cut or its role rows
// were omitted.
func (r ruleTurn) assertLostInCut(t *testing.T) {
	t.Helper()
	r.assertNotFound(t, reasonCutBefore, reasonCutAfter)
}

// assertCutNoQuestion checks a question that old cut data lost: not_found, and never an earlier question. The kept part
// of such a value can end inside an earlier answer, so the reason is answered or one of the cut ones.
func (r ruleTurn) assertCutNoQuestion(t *testing.T) {
	t.Helper()
	r.assertNotFound(t, reasonCutAfter, reasonCutBefore, reasonAnswered)
}
