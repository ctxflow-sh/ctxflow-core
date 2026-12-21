package migrate

import (
	"os"
	"strings"
	"testing"
)

// The dev/compose script carries the SQL of roles.sql word for word, after a psql prelude: the two cannot drift.
func TestRolesScriptCarriesRolesSQL(t *testing.T) {
	raw, err := os.ReadFile("../../../../docker/initdb/01-roles.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(raw), "<<'SQL'\n")
	if !ok {
		t.Fatal("no SQL heredoc in docker/initdb/01-roles.sh")
	}
	body, _, ok := strings.Cut(rest, "\nSQL\n")
	if !ok {
		t.Fatal("the SQL heredoc of docker/initdb/01-roles.sh is not closed")
	}
	const endOfPrelude = "word for word (the command `ctxflow bootstrap-roles` runs it).\n"
	_, body, ok = strings.Cut(body, endOfPrelude)
	if !ok {
		t.Fatal("the psql prelude of docker/initdb/01-roles.sh has changed: update this test")
	}
	if body != strings.TrimRight(rolesSQL, "\n") {
		t.Fatal("the SQL of docker/initdb/01-roles.sh differs from roles.sql: copy the file after the psql prelude of the script")
	}
}
