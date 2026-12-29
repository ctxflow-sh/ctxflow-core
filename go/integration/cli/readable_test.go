//go:build integration

package cli

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The texts of the conversation: a question of several lines and an answer of one line, both far longer than a cell.
var (
	longQuestion = []string{
		"first line of the question " + strings.Repeat("alpha ", 40) + "end-of-first",
		"second line of the question " + strings.Repeat("bravo ", 40) + "end-of-second",
	}
	longAnswer = "the answer " + strings.Repeat("charlie ", 60) + "end-of-answer"
)

const unanswered = "a question that gets no answer"

// blockFields are the fields of the block of a turn, in order (F5).
var blockFields = []string{"seq", "startedAt", "model", "status", "question", "answer"}

// TestReadableConversation checks the blocks of `conversations get-chat` without --json (F5).
func TestReadableConversation(t *testing.T) {
	s := harness.StartServer(t)
	w := harness.SeedWorld(t, s)
	tenant := w.A.Tenant
	cred := harness.Bearer(w.A.PersonalToken.Secret)
	harness.IngestOK(t, s, tenant.Secret, turnExport(1, strings.Join(longQuestion, "\n"), longAnswer))
	harness.IngestOK(t, s, tenant.Secret, turnExport(2, unanswered, ""))
	ref := harness.ConversationRefOf(t, s, cred, tenant, "readable", 2)
	assertSeededTexts(t, s, cred, tenant, ref)

	stdout := run(t, client(s, w.A.PersonalToken.Secret),
		"conversations", "get-chat", "--environment-id", tenant.EnvironmentID, "--conversation-ref", ref)
	blocks := turnBlocks(stdout)
	if len(blocks) != 2 {
		t.Fatalf("F5: %d blocks of turns, want 2 separated by an empty line:\n%s", len(blocks), stdout)
	}

	t.Run("F5: each block has its fields, one per line, in order", func(t *testing.T) {
		for _, block := range blocks {
			assertFieldOrder(t, block)
		}
	})
	t.Run("F5: a text of several lines goes below its name, indented and whole", func(t *testing.T) {
		assertIndented(t, blocks[0], "question", longQuestion)
	})
	t.Run("F5: a long answer is whole", func(t *testing.T) {
		assertContains(t, blocks[0][fieldLine(t, blocks[0], "answer")], longAnswer)
	})
	t.Run("F5: the blocks are in the order of the turns", func(t *testing.T) {
		assertContains(t, blocks[1][fieldLine(t, blocks[1], "question")], unanswered)
	})
	t.Run("F5: a turn with no answer text gives the reason", func(t *testing.T) {
		assertContains(t, blocks[1][fieldLine(t, blocks[1], "answer")], "not_received")
	})
}

// turnExport is the agent turn n of the conversation "readable"; an empty answer is not sent.
func turnExport(n int, question, answer string) map[string]any {
	at := time.Now().UTC().Add(-time.Hour).Add(time.Duration(n) * time.Second).Format(time.RFC3339)
	attributes := []harness.KeyValue{
		harness.Attribute("openinference.span.kind", "AGENT"), harness.Attribute("session.id", "readable"),
		harness.Attribute("user.id", "reader"), harness.Attribute("input.value", question),
	}
	if answer != "" {
		attributes = append(attributes, harness.Attribute("output.value", answer))
	}
	return harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{harness.WireSpan(harness.WireSpanOptions{
		TraceID: harness.TraceOf(n), SpanID: harness.SpanOf(n), Name: "agent",
		Start: harness.Nano(at, 0), End: harness.Nano(at, 500), Attributes: attributes,
	})}})
}

// assertSeededTexts checks that the API holds the texts the output is compared with.
func assertSeededTexts(t *testing.T, s *harness.Server, cred harness.Credential, tenant harness.Tenant, ref string) {
	t.Helper()
	type text struct {
		State string  `json:"state"`
		Text  *string `json:"text"`
	}
	chat := harness.OK[struct {
		Turns []struct {
			Question text `json:"question"`
			Answer   text `json:"answer"`
		} `json:"turns"`
	}](t, harness.API(t, s, cred, http.MethodGet, tenant.API()+"/chat?conversationRef="+ref, nil))
	if len(chat.Turns) != 2 {
		t.Fatalf("the API gives %d turns, want 2", len(chat.Turns))
	}
	harness.Equal(t, "question of turn 1", harness.Deref(t, chat.Turns[0].Question.Text, "text"),
		strings.Join(longQuestion, "\n"))
	harness.Equal(t, "answer of turn 1", harness.Deref(t, chat.Turns[0].Answer.Text, "text"), longAnswer)
	harness.Equal(t, "state of the answer of turn 2", chat.Turns[1].Answer.State, "not_received")
}

// turnBlocks is the parts of the output, separated by an empty line, that have a question, each as its lines.
func turnBlocks(stdout string) [][]string {
	var blocks [][]string
	for part := range strings.SplitSeq(stdout, "\n\n") {
		lines := strings.Split(strings.Trim(part, "\n"), "\n")
		if slices.ContainsFunc(lines, func(line string) bool { return isField(line, "question") }) {
			blocks = append(blocks, lines)
		}
	}
	return blocks
}

// isField reports whether the line starts with the name of the field, as a whole word.
func isField(line, name string) bool {
	rest, ok := strings.CutPrefix(strings.TrimLeft(line, " \t"), name)
	return ok && (rest == "" || !unicode.IsLetter([]rune(rest)[0]))
}

func fieldLine(t *testing.T, block []string, name string) int {
	t.Helper()
	i := slices.IndexFunc(block, func(line string) bool { return isField(line, name) })
	if i < 0 {
		t.Fatalf("no line of %s in the block:\n%s", name, strings.Join(block, "\n"))
	}
	return i
}

func assertFieldOrder(t *testing.T, block []string) {
	t.Helper()
	at := make([]int, len(blockFields))
	for i, name := range blockFields {
		at[i] = fieldLine(t, block, name)
	}
	if !slices.IsSorted(at) {
		t.Errorf("the fields %v are not in order in:\n%s", blockFields, strings.Join(block, "\n"))
	}
}

// assertIndented checks that the lines of the text are right below the name of the field, indented further than it.
func assertIndented(t *testing.T, block []string, name string, text []string) {
	t.Helper()
	i := fieldLine(t, block, name)
	if len(block) <= i+len(text) {
		t.Fatalf("no %d lines below %s in:\n%s", len(text), name, strings.Join(block, "\n"))
	}
	for n, want := range text {
		line := block[i+1+n]
		harness.Equal(t, "line of "+name, strings.TrimSpace(line), strings.TrimSpace(want))
		if indent(line) <= indent(block[i]) {
			t.Errorf("a line of %s is not indented: %q below %q", name, line, block[i])
		}
	}
}

func indent(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }

// environmentColumns are the columns of the table of `environments list` (F6).
var environmentColumns = []string{"id", "name", "slug", "status.state", "status.lastEventAt", "status.activeKeys"}

type listedEnvironment struct {
	ID     string `json:"id"`
	Status struct {
		State string `json:"state"`
	} `json:"status"`
}

// TestReadableEnvironments checks the declared columns of `environments list` without --json (F1, F6).
func TestReadableEnvironments(t *testing.T) {
	s := harness.StartServer(t)
	w := harness.SeedWorld(t, s)
	tenant := w.A.Tenant
	idle := harness.SeedEnvironment(t, tenant, "idle")
	// Revoking its only key gives the second environment another state: no API call is needed for the identity rows.
	harness.Exec(t, `update api_key set revoked_at = now() where id = $1`, idle.KeyID)
	listed := harness.OK[[]listedEnvironment](t, harness.API(t, s, harness.Bearer(w.A.PersonalToken.Secret),
		http.MethodGet, harness.ProjectsPath+"/"+tenant.ProjectID+"/environments", nil))
	states := map[string]string{}
	for _, e := range listed {
		states[e.ID] = e.Status.State
	}
	if len(states) != 2 || states[tenant.EnvironmentID] == states[idle.EnvironmentID] {
		t.Fatalf("want two environments in two states, got %v", states)
	}

	stdout := run(t, client(s, w.A.PersonalToken.Secret), "environments", "list", "--project-id", tenant.ProjectID)
	header, rows := table(t, stdout)
	harness.Equal(t, "F1, F6: columns, the path as header", header, environmentColumns)

	for id, state := range states {
		row := harness.Find(t, rows, "row of "+id, func(r map[string]string) bool { return r["id"] == id })
		harness.Equal(t, "F1: status.state of "+id, row["status.state"], state)
	}
	row := harness.Find(t, rows, "row of the idle environment",
		func(r map[string]string) bool { return r["id"] == idle.EnvironmentID })
	harness.Equal(t, "F1: a missing value", row["status.lastEventAt"], "-")
}

// table reads a table aligned with spaces: the names of the header, which is the first line, and each row by those
// names. A cell starts where its name starts in the header.
func table(t *testing.T, stdout string) (header []string, rows []map[string]string) {
	t.Helper()
	lines := strings.Split(strings.Trim(stdout, "\n"), "\n")
	header = strings.Fields(lines[0])
	starts := make([]int, len(header))
	from := 0
	for i, name := range header {
		starts[i] = from + strings.Index(lines[0][from:], name)
		from = starts[i] + len(name)
	}
	for _, line := range lines[1:] {
		cells := []rune(line)
		row := map[string]string{}
		for i, name := range header {
			end := len(cells)
			if i+1 < len(header) {
				end = min(end, starts[i+1])
			}
			row[name] = strings.TrimSpace(string(cells[min(starts[i], end):end]))
		}
		rows = append(rows, row)
	}
	return header, rows
}
