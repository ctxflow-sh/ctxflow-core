//go:build integration

package cli

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// describedInput is what the test reads of a parameter or of a schema of the served document.
type describedInput struct {
	Ref         string                    `json:"$ref"`
	Name        string                    `json:"name"`
	In          string                    `json:"in"`
	Description string                    `json:"description"`
	Properties  map[string]describedInput `json:"properties"`
	AllOf       []describedInput          `json:"allOf"`
	AnyOf       []describedInput          `json:"anyOf"`
	OneOf       []describedInput          `json:"oneOf"`
}

// describedOperation is the inputs of one operation of the served document.
type describedOperation struct {
	ID         string           `json:"operationId"`
	Tags       []string         `json:"tags"`
	Parameters []describedInput `json:"parameters"`
	Body       struct {
		Content map[string]struct {
			Schema describedInput `json:"schema"`
		} `json:"content"`
	} `json:"requestBody"`
}

// describedDocument is the served document with the inputs of its operations.
type describedDocument struct {
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components struct {
		Schemas    map[string]describedInput `json:"schemas"`
		Parameters map[string]describedInput `json:"parameters"`
	} `json:"components"`
}

// TestEveryFlagShowsItsDescription compares the help of every command with the served document: the description of
// each path and query parameter and of each top-level body property is in the help of its flag.
func TestEveryFlagShowsItsDescription(t *testing.T) {
	s := harness.StartServer(t)
	var doc describedDocument
	res := harness.Raw(t, s, http.MethodGet, "/api/v1/openapi.json", nil, nil).RequireStatus(t, http.StatusOK)
	if err := json.Unmarshal(res.Body, &doc); err != nil {
		t.Fatalf("served document: %v", err)
	}
	checked := 0
	for path, item := range doc.Paths {
		var shared []describedInput
		if raw, ok := item["parameters"]; ok {
			if err := json.Unmarshal(raw, &shared); err != nil {
				t.Fatalf("parameters of %s: %v", path, err)
			}
		}
		for _, known := range pathOperations(t, item) {
			op := doc.operation(t, item, known.ID)
			op.Parameters = append(op.Parameters, shared...)
			checked += assertFlagHelp(t, op, doc.inputs(op))
		}
	}
	if checked == 0 {
		t.Fatal("no flag was checked")
	}
}

// operation reads the operation id of a path item with its inputs.
func (d describedDocument) operation(t *testing.T, item map[string]json.RawMessage, id string) describedOperation {
	t.Helper()
	for _, raw := range item {
		var op describedOperation
		// The members of a path item that are not operations do not have this shape or this id.
		if json.Unmarshal(raw, &op) == nil && op.ID == id {
			return op
		}
	}
	t.Fatalf("operation %s cannot be read with its inputs", id)
	return describedOperation{}
}

// inputs is the description of each input of an operation, by name.
func (d describedDocument) inputs(op describedOperation) map[string]string {
	found := map[string]string{}
	for _, p := range op.Parameters {
		if p.Ref != "" {
			p = d.Components.Parameters[refName(p.Ref)]
		}
		if p.In == "path" || p.In == "query" {
			found[p.Name] = p.Description
		}
	}
	for _, content := range op.Body.Content {
		d.properties(content.Schema, found)
	}
	return found
}

// properties adds the top-level properties of a body schema, through references and composition. `$schema` is not a
// property of the request.
func (d describedDocument) properties(s describedInput, found map[string]string) {
	if s.Ref != "" {
		d.properties(d.Components.Schemas[refName(s.Ref)], found)
	}
	for name, property := range s.Properties {
		if name != "$schema" {
			found[name] = d.description(property)
		}
	}
	for _, member := range slices.Concat(s.AllOf, s.AnyOf, s.OneOf) {
		d.properties(member, found)
	}
}

// description is the text of a schema: its own, else the one of what it refers to, else the first of its members.
func (d describedDocument) description(s describedInput) string {
	if s.Description != "" {
		return s.Description
	}
	if s.Ref != "" {
		return d.description(d.Components.Schemas[refName(s.Ref)])
	}
	for _, member := range slices.Concat(s.AllOf, s.AnyOf, s.OneOf) {
		if text := d.description(member); text != "" {
			return text
		}
	}
	return ""
}

// refName is the component name of a local $ref.
func refName(ref string) string { return ref[strings.LastIndex(ref, "/")+1:] }

// assertFlagHelp checks the help of the command of op against the descriptions of its inputs, and returns how many it
// checked.
func assertFlagHelp(t *testing.T, op describedOperation, inputs map[string]string) int {
	t.Helper()
	if len(inputs) == 0 {
		return 0
	}
	group, command := groupName(op.Tags[0]), commandName(op.Tags[0], op.ID)
	help := flagHelp(section(t, run(t, map[string]string{}, group, command, "--help"), "Flags:"))
	for _, name := range slices.Sorted(maps.Keys(inputs)) {
		flag, want := strings.Join(splitWords(name), "-"), plainText(inputs[name])
		got, ok := help[flag]
		switch {
		case !ok:
			t.Errorf("`ctxflow %s %s --help` has no --%s", group, command, flag)
		case want == "":
			t.Errorf("%s: input %q has no description in the served document", op.ID, name)
		case !strings.Contains(got, want):
			t.Errorf("`ctxflow %s %s --help`: --%s does not show its description\ngot:  %s\nwant: %s", group, command, flag, got, want)
		}
	}
	return len(inputs)
}

// flagHelp is the help of each flag, by name without dashes; the lines after a flag that name no other one are its own.
func flagHelp(lines []string) map[string]string {
	help := map[string]string{}
	flag := ""
	for _, line := range lines {
		if _, rest, ok := strings.Cut(line, "--"); ok && strings.HasPrefix(strings.TrimSpace(line), "-") {
			flag, line, _ = strings.Cut(rest, " ")
			flag, _, _ = strings.Cut(flag, "[")
		}
		help[flag] = plainText(help[flag] + " " + line)
	}
	return help
}

// plainText is the text as the help writes it: without backquotes, whatever its line breaks.
func plainText(text string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(text, "`", "")), " ")
}

// TestServerCommandsHelp checks that the commands of the operator of a server give their help with no variable at all:
// no configuration and no database, wherever the help flag is among the arguments.
func TestServerCommandsHelp(t *testing.T) {
	for _, command := range []string{"serve", "migrate", "sweep", "openapi"} {
		for _, args := range [][]string{{"--help"}, {"-h"}, {"extra", "--help"}, {"extra", "-h"}} {
			args = append([]string{command}, args...)
			t.Run(strings.Join(args, " "), func(t *testing.T) {
				res := harness.RunClient(t, map[string]string{}, args...)
				harness.Equal(t, "exit status", res.ExitCode, 0)
				harness.Equal(t, "stderr", res.Stderr, "")
				if !strings.HasPrefix(res.Stdout, "usage: ctxflow "+command) {
					t.Errorf("stdout is not the usage of %s:\n%s", command, res.Stdout)
				}
			})
		}
	}
}
