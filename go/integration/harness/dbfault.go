package harness

import (
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// AppRoleClone is a database role with the rights of the app role, so a test can refuse its logins and cut its
// connections without touching ctxflow_app, which every other test of the run uses.
type AppRoleClone struct {
	// URL is the connection URL of the role on the database of the package; run a server with WithDatabaseURL(URL).
	URL  string
	name string
}

// NewAppRoleClone creates the role (a member of the app role, with a login) and drops it when the test ends.
func NewAppRoleClone(t testing.TB) AppRoleClone {
	t.Helper()
	name := "ctxflow_it_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	ident := pgx.Identifier{name}.Sanitize()
	Exec(t, "create role "+ident+" login password '"+name+"' in role ctxflow_app")
	u, err := url.Parse(AppURL)
	if err != nil {
		t.Fatalf("app URL: %v", err)
	}
	u.User = url.UserPassword(name, name)
	c := AppRoleClone{URL: u.String(), name: name}
	t.Cleanup(func() {
		c.cutConnections(t)
		Exec(t, "drop role if exists "+ident)
	})
	return c
}

func (c AppRoleClone) cutConnections(t testing.TB) {
	t.Helper()
	Exec(t, `select pg_terminate_backend(pid) from pg_stat_activity where usename = $1 and pid <> pg_backend_pid()`, c.name)
}

// Deny refuses new logins of the role and terminates its open connections: the database is down for a server that
// runs as this role.
func (c AppRoleClone) Deny(t testing.TB) {
	t.Helper()
	Exec(t, "alter role "+pgx.Identifier{c.name}.Sanitize()+" nologin")
	c.cutConnections(t)
}

// Allow lets the role log in again.
func (c AppRoleClone) Allow(t testing.TB) {
	t.Helper()
	Exec(t, "alter role "+pgx.Identifier{c.name}.Sanitize()+" login")
}
