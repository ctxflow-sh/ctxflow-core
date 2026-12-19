package harness

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// EmptyInstance is a database with no user in it, as a fresh instance has.
type EmptyInstance struct {
	// AppURL and AdminURL are the URLs of the app role and of the superuser on the copy.
	AppURL   string
	AdminURL string
}

// NewEmptyInstance copies the empty migrated template (see templateDB) into a new database with no user in it, as a
// fresh instance is, and drops the copy when the test ends.
func NewEmptyInstance(t testing.TB) EmptyInstance {
	t.Helper()
	name := "empty_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	if err := copyDatabase(AdminURL, name, templateDB); err != nil {
		t.Fatalf("empty instance: %v", err)
	}
	t.Cleanup(func() { dropDatabase(AdminURL, name) })
	return EmptyInstance{AppURL: onDatabase(AppURL, name), AdminURL: onDatabase(AdminURL, name)}
}
