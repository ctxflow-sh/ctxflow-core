//go:build integration

package cli

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// destructive is the operations that destroy or stop something, written by hand from the specification (D1).
var destructive = []string{
	"deleteScore", "deleteAnnotationQueue", "deleteLlmConnection", "deleteModelPrice", "revokeApiKey", "eraseEndUser",
	"archiveAnnotationQueue", "updateEnvironmentSettings", "updateProjectSettings", "deleteAlertRule", "deleteAlertChannel",
}

// yesFlag is the line of the --yes flag in the help of a command.
var yesFlag = regexp.MustCompile(`(?m)^\s+(-\w, )?--yes\b.*$`)

// TestDestructiveOperationsAreMarked checks the marks of the served document and the --yes flag of the commands.
func TestDestructiveOperationsAreMarked(t *testing.T) {
	s := harness.StartServer(t)
	operations := servedOperations(t, s)

	t.Run("D1: x-destructive is true in exactly the listed operations, and no other has the key", func(t *testing.T) {
		marked, want := map[string]string{}, map[string]string{}
		for _, op := range operations {
			if op.Destructive != nil {
				marked[op.ID] = string(op.Destructive)
			}
		}
		for _, id := range destructive {
			want[id] = "true"
		}
		harness.Equal(t, "operations with x-destructive", marked, want)
	})
	t.Run("D3: a command has --yes if and only if its operation is destructive", func(t *testing.T) {
		assertYesFlags(t, operations)
	})
}

func assertYesFlags(t *testing.T, operations []operation) {
	t.Helper()
	for _, op := range operations {
		group, command := groupName(op.Tags[0]), commandName(op.Tags[0], op.ID)
		line := yesFlag.FindString(run(t, map[string]string{}, group, command, "--help"))
		want := slices.Contains(destructive, op.ID)
		if got := line != ""; got != want {
			t.Errorf("`ctxflow %s %s --help` (%s) has --yes: %t, want %t", group, command, op.ID, got, want)
			continue
		}
		if want && !strings.Contains(line, "do not ask for confirmation") {
			t.Errorf("`ctxflow %s %s --help` does not say what --yes does: %q", group, command, line)
		}
	}
}

type deleteSuite struct {
	s     *harness.Server
	w     *harness.World
	price harness.ModelPrice
}

// TestDestructiveCommandWithoutATerminal deletes a model price as a script does: the standard input of the client is
// /dev/null and its outputs are pipes, so there is no terminal to ask on.
func TestDestructiveCommandWithoutATerminal(t *testing.T) {
	s := harness.StartServer(t)
	f := &deleteSuite{s: s, w: harness.SeedWorld(t, s)}
	f.price = harness.CreateModelPrice(t, s, harness.Bearer(f.token()), f.w.A.Tenant.ProjectID,
		map[string]any{"model": "kept-model", "inputUsd": "1", "outputUsd": "2"})
	t.Run("D5: without --yes, exit 2 and nothing is sent", f.refusedWithoutYes)
	t.Run("D3: with --yes the row is deleted", f.deletedWithYes)
}

func (f *deleteSuite) token() string { return f.w.A.PersonalToken.Secret }

func (f *deleteSuite) command(extra ...string) []string {
	return append([]string{
		"model-prices", "delete", "--project-id", f.w.A.Tenant.ProjectID, "--price-id", f.price.ID,
	}, extra...)
}

func (f *deleteSuite) rows(t *testing.T) int {
	t.Helper()
	return harness.One[int](t, `select count(*)::int from model_price where id = $1`, f.price.ID)
}

func (f *deleteSuite) listed(t *testing.T) []harness.ModelPrice {
	t.Helper()
	stdout := run(t, client(f.s, f.token()), "model-prices", "list", "--project-id", f.w.A.Tenant.ProjectID, "--json")
	return decodeOutput[[]harness.ModelPrice](t, stdout)
}

func (f *deleteSuite) refusedWithoutYes(t *testing.T) {
	before := harness.SnapshotWorld(t, f.w)

	stderr := assertFails(t, client(f.s, f.token()), 2, f.command()...)

	assertContains(t, stderr, "--yes")
	assertContains(t, stderr, "terminal")
	harness.Equal(t, "rows of the price", f.rows(t), 1)
	before.AssertUnchanged(t, f.w)
	listed := harness.Only(t, f.listed(t), "price listed before the delete")
	harness.Equal(t, "id of the listed price", listed.ID, f.price.ID)
}

func (f *deleteSuite) deletedWithYes(t *testing.T) {
	other := harness.SnapshotTenant(t, f.w.B.Tenant.TenantID)

	run(t, client(f.s, f.token()), f.command("--yes")...)

	harness.Equal(t, "rows of the price", f.rows(t), 0)
	harness.Equal(t, "prices read back", len(f.listed(t)), 0)
	harness.AssertUnchanged(t, f.w.B.Tenant.TenantID, other)
}
