package prompts

import (
	"context"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/textx"
)

// The messages of the errors of the prompts.
const (
	promptNotFoundMessage      = "Prompt not found"
	versionNotFoundMessage     = "Prompt version not found"
	environmentNotFoundMessage = "Environment not found"
	nameTakenMessage           = "A prompt with this name already exists"
	archivedMessage            = "The prompt is archived: restore it first"
)

func queries(tx db.TenantTx) *Queries { return New(db.Q(tx)) }

// readPrompts returns the prompts of a project, or the one with id, each with its live publications.
func readPrompts(ctx context.Context, tx db.TenantTx, p ListPromptsParams) ([]Prompted, error) {
	rows, err := queries(tx).ListPrompts(ctx, p)
	if err != nil {
		return nil, db.Wrap(err, "list prompts")
	}
	ids := slicesx.Map(rows, func(r ListPromptsRow) string { return r.ID })
	live, err := livePublications(ctx, tx, p.TenantID, p.ProjectID, ids)
	if err != nil {
		return nil, err
	}
	return slicesx.Map(rows, func(r ListPromptsRow) Prompted {
		return Prompted{ListPromptsRow: r, Live: slicesx.NonNil(live[r.ID])}
	}), nil
}

// readPrompt returns one prompt, or a NOT_FOUND domain error.
func readPrompt(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) (Prompted, error) {
	prompts, err := readPrompts(ctx, tx, ListPromptsParams{TenantID: tenantID, ProjectID: projectID, ID: &id, IncludeArchived: true})
	if err != nil {
		return Prompted{}, err
	}
	if len(prompts) == 0 {
		return Prompted{}, apierr.NewNotFound(promptNotFoundMessage)
	}
	return prompts[0], nil
}

// livePublications is the live publication of each environment, by prompt id.
func livePublications(ctx context.Context, tx db.TenantTx, tenantID, projectID string, promptIDs []string) (map[string][]Live, error) {
	rows, err := queries(tx).LiveRollouts(ctx, LiveRolloutsParams{TenantID: tenantID, ProjectID: projectID, PromptIds: promptIDs})
	if err != nil {
		return nil, db.Wrap(err, "live publications")
	}
	served, err := variantsOf(ctx, tx, tenantID, projectID, slicesx.Map(rows, func(r LiveRolloutsRow) string { return r.RolloutID }))
	if err != nil {
		return nil, err
	}
	out := map[string][]Live{}
	for _, r := range rows {
		out[r.PromptID] = append(out[r.PromptID], Live{EnvironmentID: r.EnvironmentID, PublishedAt: r.CreatedAt, Variants: served[r.RolloutID]})
	}
	return out, nil
}

// variantsOf is the variants of publications, by rollout id, each by ascending version.
func variantsOf(ctx context.Context, tx db.TenantTx, tenantID, projectID string, rolloutIDs []string) (map[string][]Variant, error) {
	rows, err := queries(tx).ListVariants(ctx, ListVariantsParams{TenantID: tenantID, ProjectID: projectID, RolloutIds: rolloutIDs})
	if err != nil {
		return nil, db.Wrap(err, "list variants")
	}
	out := map[string][]Variant{}
	for _, r := range rows {
		out[r.RolloutID] = append(out[r.RolloutID], Variant{Version: r.Version, Weight: r.Weight})
	}
	return out, nil
}

// readRollouts returns the publications of a prompt in an environment, newest first, with their variants.
func readRollouts(ctx context.Context, tx db.TenantTx, p ListRolloutsParams) ([]Rollout, error) {
	rows, err := queries(tx).ListRollouts(ctx, p)
	if err != nil {
		return nil, db.Wrap(err, "list publications")
	}
	served, err := variantsOf(ctx, tx, p.TenantID, p.ProjectID, slicesx.Map(rows, func(r PromptRollout) string { return r.ID }))
	if err != nil {
		return nil, err
	}
	return slicesx.Map(rows, func(r PromptRollout) Rollout { return Rollout{PromptRollout: r, Variants: served[r.ID]} }), nil
}

// lockPromptRow locks one prompt until the transaction ends, or a NOT_FOUND domain error.
func lockPromptRow(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) (Prompt, error) {
	row, err := queries(tx).LockPrompt(ctx, LockPromptParams{TenantID: tenantID, ProjectID: projectID, ID: id})
	return lookup.Or(row, err, "lock prompt", apierr.NewNotFound(promptNotFoundMessage))
}

// requirePrompt is NOT_FOUND when the project has no such prompt, archived or not.
func requirePrompt(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) error {
	rows, err := queries(tx).ListPrompts(ctx, ListPromptsParams{TenantID: tenantID, ProjectID: projectID, ID: &id, IncludeArchived: true})
	if err == nil && len(rows) == 0 {
		return apierr.NewNotFound(promptNotFoundMessage)
	}
	return db.Wrap(err, "find prompt")
}

// requireEnvironment is NOT_FOUND when the project has no such live environment.
func requireEnvironment(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) error {
	if !textx.IsStorable(id) {
		return apierr.NewNotFound(environmentNotFoundMessage)
	}
	exists, err := queries(tx).EnvironmentExists(ctx, EnvironmentExistsParams{TenantID: tenantID, ProjectID: projectID, ID: id})
	if err == nil && !exists {
		return apierr.NewNotFound(environmentNotFoundMessage)
	}
	return db.Wrap(err, "find environment")
}

// addPrompt adds a prompt; a name the project has, archived or not, is a CONFLICT.
func addPrompt(ctx context.Context, tx db.TenantTx, p InsertPromptParams) error {
	err := queries(tx).InsertPrompt(ctx, p)
	if constraint, ok := db.UniqueViolation(err); ok && constraint == "prompt_name_uq" {
		return apierr.NewConflict(nameTakenMessage)
	}
	return db.Wrap(err, "insert prompt")
}

func changePrompt(ctx context.Context, tx db.TenantTx, p UpdatePromptParams) error {
	return db.Wrap(queries(tx).UpdatePrompt(ctx, p), "update prompt")
}

// addVersion stores a text as the next version of a prompt.
func addVersion(ctx context.Context, tx db.TenantTx, p InsertVersionParams) (PromptVersion, error) {
	p.ID = uuid.NewString()
	v, err := queries(tx).InsertVersion(ctx, p)
	return v, db.Wrap(err, "insert version")
}

func readVersions(ctx context.Context, tx db.TenantTx, p ListVersionsParams) ([]PromptVersion, error) {
	rows, err := queries(tx).ListVersions(ctx, p)
	return rows, db.Wrap(err, "list versions")
}

// findVersionIDs is the id of each of the versions of the variants, in their order; NOT_FOUND when the prompt lacks one.
func findVersionIDs(ctx context.Context, tx db.TenantTx, p VersionIDsParams) ([]string, error) {
	rows, err := queries(tx).VersionIDs(ctx, p)
	if err != nil {
		return nil, db.Wrap(err, "find versions")
	}
	byNumber := make(map[int32]string, len(rows))
	for _, r := range rows {
		byNumber[r.Version] = r.ID
	}
	return slicesx.MapErr(p.Versions, func(version int32) (string, error) {
		id, ok := byNumber[version]
		if !ok {
			return "", apierr.NewNotFound(versionNotFoundMessage)
		}
		return id, nil
	})
}

// addRollout stores a publication with its variants.
func addRollout(ctx context.Context, tx db.TenantTx, p InsertRolloutParams, versions []string, variants []Variant) (Rollout, error) {
	p.ID = uuid.NewString()
	row, err := queries(tx).InsertRollout(ctx, p)
	if err != nil {
		return Rollout{}, db.Wrap(err, "insert publication")
	}
	err = queries(tx).InsertVariants(ctx, InsertVariantsParams{
		RolloutID: row.ID, TenantID: p.TenantID, ProjectID: p.ProjectID, VersionIds: versions,
		Weights: slicesx.Map(variants, func(v Variant) int32 { return v.Weight }),
	})
	if err != nil {
		return Rollout{}, db.Wrap(err, "insert variants")
	}
	served, err := variantsOf(ctx, tx, p.TenantID, p.ProjectID, []string{row.ID})
	return Rollout{PromptRollout: row, Variants: served[row.ID]}, err
}

func readLiveTexts(ctx context.Context, tx db.TenantTx, p LiveTextsParams) ([]LiveTextsRow, error) {
	rows, err := queries(tx).LiveTexts(ctx, p)
	return rows, db.Wrap(err, "read the live texts")
}

// liveRollout is the live publication of a prompt in an environment, nil when nothing is published.
func liveRollout(ctx context.Context, tx db.TenantTx, p ListRolloutsParams) (*Rollout, error) {
	p.BeforeAt, p.RowLimit = endOfTime, 1
	rollouts, err := readRollouts(ctx, tx, p)
	if err != nil || len(rollouts) == 0 {
		return nil, err
	}
	return &rollouts[0], nil
}
