package migrate

import (
	"os"
	"strings"
	"testing"
)

// The dev/compose script carries the SQL of roles.sql word for word: the two cannot drift.
func TestRolesScriptCarriesRolesSQL(t *testing.T) {
	script, err := os.ReadFile("../../../../docker/initdb/01-roles.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), strings.TrimRight(rolesSQL, "\n")+"\nSQL\n") {
		t.Fatal("docker/initdb/01-roles.sh does not carry roles.sql verbatim: copy the file after the psql prelude of the script")
	}
}
