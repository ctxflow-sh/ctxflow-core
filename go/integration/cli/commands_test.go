//go:build integration

package cli

import (
	"encoding/json"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// operation is what the tests read of one operation of the served document.
type operation struct {
	ID   string   `json:"operationId"`
	Tags []string `json:"tags"`
	// Destructive is the x-destructive member as written; nil when the operation does not have it.
	Destructive json.RawMessage `json:"x-destructive"`
}

// reservedCommands are the top-level commands of the binary that are not API groups: no group may take their name.
var reservedCommands = []string{
	"serve", "openapi", "migrate", "sweep", "span", "oauth-client", "setup", "reset-password", "bootstrap-roles",
	"help", "completion", "version",
}

// examples pins names by hand, so that a mistake of the rule in this test cannot agree with the same mistake of the
// binary.
var examples = []struct{ tag, operationID, command string }{
	{"Traces", "listTraces", "traces list"},
	{"Traces", "listSpans", "traces list-spans"},
	{"Ledger", "getLedgerEvent", "ledger get-event"},
	{"API keys", "rotateApiKey", "api-keys rotate"},
	{"Turns", "getTurnText", "turns get-text"},
	{"End users", "eraseEndUser", "end-users erase"},
	{"Actions", "listActionCalls", "actions list-calls"},
	{"Projects", "listProjects", "projects list"},
}

// TestEveryOperationHasACommand compares the commands the binary lists with the operations of the document the running
// server serves: one command per operation, none for anything else, no two operations with one name.
func TestEveryOperationHasACommand(t *testing.T) {
	s := harness.StartServer(t)
	operations := servedOperations(t, s)
	expected := expectedCommands(t, operations)
	// The commands describe themselves without a server, a token or any configuration.
	none := map[string]string{}

	t.Run("the literal examples of the naming rule", func(t *testing.T) { assertExamples(t, operations, expected) })
	t.Run("help lists one group per tag, apart from the other commands", func(t *testing.T) {
		harness.Equal(t, "API groups of `ctxflow help`", helpGroups(t, run(t, none, "help")), slices.Sorted(maps.Keys(expected)))
	})
	for _, group := range slices.Sorted(maps.Keys(expected)) {
		t.Run(group, func(t *testing.T) { assertGroup(t, none, group, expected[group]) })
	}
}

// servedOperations reads the operations of GET /api/v1/openapi.json.
func servedOperations(t *testing.T, s *harness.Server) []operation {
	t.Helper()
	res := harness.Raw(t, s, http.MethodGet, "/api/v1/openapi.json", nil, nil).RequireStatus(t, http.StatusOK)
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(res.Body, &doc); err != nil {
		t.Fatalf("served document: %v", err)
	}
	var operations []operation
	for _, item := range doc.Paths {
		operations = append(operations, pathOperations(t, item)...)
	}
	if len(operations) == 0 {
		t.Fatal("the served document has no operation")
	}
	return operations
}

// pathOperations reads the operations of one path item; its other members (parameters, summary) are not operations.
func pathOperations(t *testing.T, item map[string]json.RawMessage) []operation {
	t.Helper()
	var operations []operation
	for _, method := range []string{"get", "put", "post", "delete", "patch", "head", "options", "trace"} {
		raw, ok := item[method]
		if !ok {
			continue
		}
		var op operation
		if err := json.Unmarshal(raw, &op); err != nil || op.ID == "" || len(op.Tags) != 1 {
			t.Fatalf("served operation without one operationId and one tag: %v %s", err, raw)
		}
		operations = append(operations, op)
	}
	return operations
}

// expectedCommands is the sorted commands of each group, by the naming rule. It fails on two operations with the same
// name and on a group with the name of another command.
func expectedCommands(t *testing.T, operations []operation) map[string][]string {
	t.Helper()
	owners := map[string]string{}
	groups := map[string][]string{}
	for _, op := range operations {
		group, command := groupName(op.Tags[0]), commandName(op.Tags[0], op.ID)
		if other, taken := owners[group+" "+command]; taken {
			t.Errorf("collision: %s and %s are both `%s %s`", other, op.ID, group, command)
		}
		owners[group+" "+command] = op.ID
		groups[group] = append(groups[group], command)
	}
	for group, commands := range groups {
		slices.Sort(commands)
		harness.AssertLacks(t, "group names", reservedCommands, group)
	}
	return groups
}

// groupName is the tag in lower case with `-` for spaces.
func groupName(tag string) string { return strings.ReplaceAll(strings.ToLower(tag), " ", "-") }

// commandName is the words of the operationId without the first run, never at the first word, that equals the words of
// the tag compared in singular; joined with `-`.
func commandName(tag, operationID string) string {
	words := splitWords(operationID)
	tagWords := singulars(strings.Fields(strings.ToLower(tag)))
	single := singulars(words)
	for i := 1; i+len(tagWords) <= len(words); i++ {
		if slices.Equal(single[i:i+len(tagWords)], tagWords) {
			return strings.Join(slices.Delete(words, i, i+len(tagWords)), "-")
		}
	}
	return strings.Join(words, "-")
}

// wordPattern matches one word of a camelCase identifier: an acronym before another word, a word, or a last acronym.
var wordPattern = regexp.MustCompile(`[A-Z]+[a-z0-9]*|[a-z0-9]+`)

// splitWords splits a camelCase identifier into lower-case words; an acronym followed by a word is its own word.
func splitWords(id string) []string {
	var words []string
	for _, w := range wordPattern.FindAllString(id, -1) {
		upper := strings.IndexFunc(w, func(r rune) bool { return !unicode.IsUpper(r) })
		if upper > 1 {
			words = append(words, strings.ToLower(w[:upper-1]))
			w = w[upper-1:]
		}
		words = append(words, strings.ToLower(w))
	}
	return words
}

// singulars is the words in singular.
func singulars(words []string) []string {
	return harness.Pluck(words, func(w string) string {
		if stem, ok := strings.CutSuffix(w, "ies"); ok {
			return stem + "y"
		}
		return strings.TrimSuffix(w, "s")
	})
}

// assertExamples checks the literal names against both the rule of this test and the served document.
func assertExamples(t *testing.T, operations []operation, expected map[string][]string) {
	t.Helper()
	for _, e := range examples {
		harness.Find(t, operations, e.tag+"/"+e.operationID, func(op operation) bool {
			return op.ID == e.operationID && op.Tags[0] == e.tag
		})
		group, command, _ := strings.Cut(e.command, " ")
		harness.Equal(t, "name of "+e.operationID, groupName(e.tag)+" "+commandName(e.tag, e.operationID), e.command)
		harness.AssertHas(t, "commands of "+group, expected[group], command)
	}
}

// assertGroup checks that the group lists exactly the expected commands and that each one has its own help.
func assertGroup(t *testing.T, env map[string]string, group string, commands []string) {
	t.Helper()
	listed := firstWords(section(t, run(t, env, group, "--help"), "Available Commands:"))
	slices.Sort(listed)
	harness.Equal(t, "commands of `ctxflow "+group+" --help`", listed, commands)
	for _, command := range commands {
		usage := run(t, env, group, command, "--help")
		if !strings.Contains(usage, "ctxflow "+group+" "+command+" [flags]") {
			t.Errorf("`ctxflow %s %s --help` is not the help of the command:\n%s", group, command, usage)
		}
	}
}

// helpGroups is the sorted names of the API groups of `ctxflow help`.
func helpGroups(t *testing.T, help string) []string {
	t.Helper()
	groups := firstWords(section(t, help, "API commands:"))
	slices.Sort(groups)
	return groups
}

// section is the indented lines after the line that starts with heading, up to the next blank line. A blank line right
// after the heading does not end it.
func section(t *testing.T, text, heading string) []string {
	t.Helper()
	_, rest, found := strings.Cut("\n"+text, "\n"+heading)
	if !found {
		t.Fatalf("no %q section in:\n%s", heading, text)
	}
	_, body, _ := strings.Cut(rest, "\n")
	block, _, _ := strings.Cut(strings.TrimLeft(body, "\n"), "\n\n")
	return strings.Split(strings.TrimRight(block, "\n"), "\n")
}

// firstWords is the first word of each line.
func firstWords(lines []string) []string {
	var words []string
	for _, line := range lines {
		if fields := strings.Fields(line); len(fields) > 0 {
			words = append(words, fields[0])
		}
	}
	return words
}
