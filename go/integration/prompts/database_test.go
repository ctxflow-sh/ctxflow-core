//go:build integration

package prompts

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// insufficientPrivilege is the SQLSTATE of a statement the role was not granted.
const insufficientPrivilege = "42501"

// stored is a publication of version 1 of a prompt that has a second version, with another prompt beside it.
type stored struct {
	tn                            harness.Tenant
	version, rollout, own, others string
}

func TestPromptDatabaseRules(t *testing.T) {
	f := newSuite(t)
	tn := f.newProject(t, "database")
	p := f.create(t, tn.ProjectID, "mine", "one")
	second := f.addVersion(t, tn.ProjectID, p.ID, "two")
	made := f.publish(t, tn, p.ID, variant{1, 100})
	beside := f.create(t, tn.ProjectID, "beside", "one")
	d := &stored{
		tn: tn, rollout: made.ID, own: second.ID,
		version: versionRows(t, p.ID)[0].ID, others: versionRows(t, beside.ID)[0].ID,
	}
	t.Run("a variant takes no version of another prompt", d.foreignVariant)
	t.Run("the app role updates no version, publication or variant", d.noUpdates)
}

// errRollBack undoes the statement that had to succeed.
var errRollBack = errors.New("roll back")

// addVariant copies the variant of the publication with another version, as the app role, and rolls back: every other
// column, whatever the table has, stays that of a row the database accepted.
func (d *stored) addVariant(t *testing.T, versionID string) error {
	t.Helper()
	return harness.AppTx(t, d.tn.TenantID, d.tn.ProjectID, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `insert into prompt_rollout_variant
			select (jsonb_populate_record(r, jsonb_build_object('version_id', $2::text))).*
			from prompt_rollout_variant r where r.rollout_id = $1`, d.rollout, versionID)
		if err != nil {
			return err
		}
		harness.Equal(t, "rows inserted", tag.RowsAffected(), int64(1))
		return errRollBack
	})
}

func (d *stored) foreignVariant(t *testing.T) {
	// the control: the same statement with a version of the same prompt is accepted
	if err := d.addVariant(t, d.own); !errors.Is(err, errRollBack) {
		t.Fatalf("a version of the same prompt: %v", err)
	}
	if err := d.addVariant(t, d.others); harness.PgCode(err) == "" {
		t.Errorf("a version of another prompt: %v, want a refusal of the database", err)
	}
}

func (d *stored) noUpdates(t *testing.T) {
	for _, c := range []struct{ table, sql, id string }{
		{"prompt_version", `update prompt_version set note = note where id = $1`, d.version},
		{"prompt_rollout", `update prompt_rollout set seed = seed where id = $1`, d.rollout},
		{"prompt_rollout_variant", `update prompt_rollout_variant set weight = weight where rollout_id = $1`, d.rollout},
	} {
		t.Run(c.table, func(t *testing.T) {
			err := harness.AppExec(t, d.tn.TenantID, d.tn.ProjectID, c.sql, c.id)
			harness.Equal(t, "SQLSTATE", harness.PgCode(err), insufficientPrivilege)
		})
	}
}
