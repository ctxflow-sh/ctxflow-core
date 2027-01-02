package harness

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// EmptyInstance is a database with no user in it, as a fresh instance has.
type EmptyInstance struct {
	// AppURL and AdminURL are the URLs of the app role and of the superuser on the copy.
	AppURL   string
	AdminURL string
	// ownerURL is the role that migrates.
	ownerURL string
}

// NewEmptyInstance copies the empty migrated template (see templateDB) into a new database with no user in it, as a
// fresh instance is, and drops the copy when the test ends.
func NewEmptyInstance(t testing.TB) EmptyInstance {
	t.Helper()
	name := pkgDBName(runID, "empty_"+uniqueSuffix())
	if err := copyDatabase(AdminURL, name, templateDB); err != nil {
		t.Fatalf("empty instance: %v", err)
	}
	t.Cleanup(func() { dropDatabase(AdminURL, name) })
	return EmptyInstance{AppURL: onDatabase(appURL, name), AdminURL: onDatabase(AdminURL, name), ownerURL: onDatabase(ownerURL, name)}
}

// Pool opens a pool of the superuser on the copy, closed when the test ends. Use it with RowsOn and OneOn to seed and
// read the rows of the instance.
func (e EmptyInstance) Pool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), e.AdminURL)
	if err != nil {
		t.Fatalf("connect to the empty instance: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// Migrate runs `ctxflow migrate` on the copy as an operator does and returns the outcome whatever the exit code.
func (e EmptyInstance) Migrate(t testing.TB) CLIResult {
	t.Helper()
	// A copy belongs to the superuser; the owner role creates objects only in a database it owns.
	u, err := url.Parse(e.ownerURL)
	if err != nil {
		t.Fatalf("owner URL: %v", err)
	}
	pool := e.Pool(t)
	ExecOn(t, pool, "alter database "+pgx.Identifier{strings.TrimPrefix(u.Path, "/")}.Sanitize()+
		" owner to "+pgx.Identifier{u.User.Username()}.Sanitize())
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "CTXFLOW_DATABASE_MIGRATION_URL=" + e.ownerURL}
	return runBinary(t, env, "", "migrate")
}

// ExecOn runs a statement as the superuser on another database (see EmptyInstance.Pool).
func ExecOn(t testing.TB, db *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := db.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}
