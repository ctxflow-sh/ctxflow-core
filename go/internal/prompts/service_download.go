package prompts

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// Target is the environment an application reads its prompts from.
type Target struct{ TenantID, ProjectID, EnvironmentID string }

// LiveTexts returns the versions the environment serves for the prompt with the name, by ascending version, each with
// its text, its weight and the seed of the publication. Empty when there is no such prompt or nothing is published.
func (s *Service) LiveTexts(ctx context.Context, t Target, name string) (out []LiveTextsRow, err error) {
	if !promptName.MatchString(name) {
		return nil, nil
	}
	err = db.WithTenant(ctx, s.pool, t.TenantID, db.Options{ProjectID: t.ProjectID, Snapshot: true},
		func(ctx context.Context, tx db.TenantTx) error {
			out, err = readLiveTexts(ctx, tx, LiveTextsParams{
				TenantID: t.TenantID, ProjectID: t.ProjectID, EnvironmentID: t.EnvironmentID, Name: name,
			})
			return err
		})
	return out, err
}
