// Package prompts manages the prompts of a project: their versions and what each environment serves.
package prompts

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/projectscope"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// Service holds the use cases of the prompts.
type Service struct {
	pool *db.Pool
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool) *Service { return &Service{pool: pool} }

// Prompted is a prompt with its newest version number and what each environment serves.
type Prompted struct {
	ListPromptsRow
	Live []Live
}

// Live is what one environment serves.
type Live struct {
	EnvironmentID string
	PublishedAt   time.Time
	Variants      []Variant
}

// Rollout is one publication of a prompt in an environment.
type Rollout struct {
	PromptRollout
	Variants []Variant
}

// NewPrompt is a prompt to add to a project, with the text of its first version.
type NewPrompt struct{ Name, Description, Text, Note string }

// Patch changes a prompt; a nil field stays as it is.
type Patch struct {
	Description *string
	Archived    *bool
}

// NewVersion is a text to add to a prompt.
type NewVersion struct{ Text, Note string }

// inProject runs fn in a transaction on a live project of the caller. A snapshot only reads.
func (s *Service) inProject(ctx context.Context, c tenant.Context, projectID string, snapshot bool,
	fn func(context.Context, db.TenantTx) error,
) error {
	return projectscope.Run(ctx, s.pool, c, projectID, snapshot, fn)
}

// onPrompt is NOT_FOUND for an id the database cannot hold: no prompt has it.
func onPrompt(promptID string) error {
	if !storable(promptID) {
		return apierr.NewNotFound(promptNotFoundMessage)
	}
	return nil
}

// List returns the prompts of a project by name; the archived ones only on request.
func (s *Service) List(ctx context.Context, c tenant.Context, projectID string, includeArchived bool) (out []Prompted, err error) {
	err = s.inProject(ctx, c, projectID, true, func(ctx context.Context, tx db.TenantTx) error {
		out, err = readPrompts(ctx, tx, ListPromptsParams{TenantID: c.TenantID, ProjectID: projectID, IncludeArchived: includeArchived})
		return err
	})
	return out, err
}

// Get returns one prompt.
func (s *Service) Get(ctx context.Context, c tenant.Context, projectID, promptID string) (out Prompted, err error) {
	if err := onPrompt(promptID); err != nil {
		return out, err
	}
	err = s.inProject(ctx, c, projectID, true, func(ctx context.Context, tx db.TenantTx) error {
		out, err = readPrompt(ctx, tx, c.TenantID, projectID, promptID)
		return err
	})
	return out, err
}

// Create adds a prompt with its first version. It publishes nothing.
func (s *Service) Create(ctx context.Context, c tenant.Context, projectID string, n NewPrompt) (out Prompted, err error) {
	for _, field := range []struct{ name, value string }{{"description", n.Description}, {"text", n.Text}, {"note", n.Note}} {
		if err := checkStorable(field.name, field.value); err != nil {
			return out, err
		}
	}
	id := uuid.NewString()
	err = s.inProject(ctx, c, projectID, false, func(ctx context.Context, tx db.TenantTx) error {
		err := addPrompt(ctx, tx, InsertPromptParams{
			ID: id, TenantID: c.TenantID, ProjectID: projectID, Name: n.Name, Description: n.Description,
		})
		if err != nil {
			return err
		}
		_, err = addVersion(ctx, tx, InsertVersionParams{
			TenantID: c.TenantID, ProjectID: projectID, PromptID: id, Text: n.Text, Note: n.Note, CreatedBy: c.AuditRef(),
		})
		if err != nil {
			return err
		}
		out, err = readPrompt(ctx, tx, c.TenantID, projectID, id)
		return err
	})
	return out, err
}

// Update changes the description of a prompt, or archives or restores it.
func (s *Service) Update(ctx context.Context, c tenant.Context, projectID, promptID string, p Patch) (out Prompted, err error) {
	if p.Description == nil && p.Archived == nil {
		return out, apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{}, Message: "nothing to change"}})
	}
	if p.Description != nil {
		if err := checkStorable("description", *p.Description); err != nil {
			return out, err
		}
	}
	if err := onPrompt(promptID); err != nil {
		return out, err
	}
	err = s.inProject(ctx, c, projectID, false, func(ctx context.Context, tx db.TenantTx) error {
		if _, err := lockPromptRow(ctx, tx, c.TenantID, projectID, promptID); err != nil {
			return err
		}
		err := changePrompt(ctx, tx, UpdatePromptParams{
			TenantID: c.TenantID, ProjectID: projectID, ID: promptID, Description: p.Description, Archived: p.Archived,
		})
		if err != nil {
			return err
		}
		out, err = readPrompt(ctx, tx, c.TenantID, projectID, promptID)
		return err
	})
	return out, err
}

// PromptRef names one prompt of a project.
type PromptRef struct {
	ProjectID, PromptID string
}

// Versions returns the versions of a prompt, newest first.
func (s *Service) Versions(ctx context.Context, c tenant.Context, ref PromptRef) (out []PromptVersion, err error) {
	projectID, promptID := ref.ProjectID, ref.PromptID
	if err := onPrompt(promptID); err != nil {
		return nil, err
	}
	err = s.inProject(ctx, c, projectID, true, func(ctx context.Context, tx db.TenantTx) error {
		if err := requirePrompt(ctx, tx, c.TenantID, projectID, promptID); err != nil {
			return err
		}
		out, err = readVersions(ctx, tx, ListVersionsParams{TenantID: c.TenantID, ProjectID: projectID, PromptID: promptID})
		return err
	})
	return out, err
}

// onActive runs fn in a transaction that holds the lock of a prompt that is not archived.
func (s *Service) onActive(ctx context.Context, c tenant.Context, projectID, promptID string,
	first, fn func(context.Context, db.TenantTx) error,
) error {
	if err := onPrompt(promptID); err != nil {
		return err
	}
	return s.inProject(ctx, c, projectID, false, func(ctx context.Context, tx db.TenantTx) error {
		if err := first(ctx, tx); err != nil {
			return err
		}
		p, err := lockPromptRow(ctx, tx, c.TenantID, projectID, promptID)
		if err != nil {
			return err
		}
		if p.ArchivedAt != nil {
			return apierr.NewConflict(archivedMessage)
		}
		return fn(ctx, tx)
	})
}

// CreateVersion adds the next version of a prompt. It publishes nothing.
func (s *Service) CreateVersion(ctx context.Context, c tenant.Context, projectID, promptID string, n NewVersion) (out PromptVersion, err error) {
	if err := checkStorable("text", n.Text); err != nil {
		return out, err
	}
	if err := checkStorable("note", n.Note); err != nil {
		return out, err
	}
	nothing := func(context.Context, db.TenantTx) error { return nil }
	err = s.onActive(ctx, c, projectID, promptID, nothing, func(ctx context.Context, tx db.TenantTx) error {
		out, err = addVersion(ctx, tx, InsertVersionParams{
			TenantID: c.TenantID, ProjectID: projectID, PromptID: promptID, Text: n.Text, Note: n.Note, CreatedBy: c.AuditRef(),
		})
		return err
	})
	return out, err
}

// inEnvironment is NOT_FOUND when the project has no such environment.
func inEnvironment(tenantID, projectID, environmentID string) func(context.Context, db.TenantTx) error {
	return func(ctx context.Context, tx db.TenantTx) error {
		if !storable(environmentID) {
			return apierr.NewNotFound(environmentNotFoundMessage)
		}
		return requireEnvironment(ctx, tx, tenantID, projectID, environmentID)
	}
}

// Publication names what to publish and where.
type Publication struct {
	ProjectID, EnvironmentID, PromptID string
}

// Publish makes the variants what the environment serves for the prompt.
func (s *Service) Publish(ctx context.Context, c tenant.Context, p Publication, variants []Variant) (out Rollout, err error) {
	if err := checkVariants(variants); err != nil {
		return out, err
	}
	here := inEnvironment(c.TenantID, p.ProjectID, p.EnvironmentID)
	err = s.onActive(ctx, c, p.ProjectID, p.PromptID, here, func(ctx context.Context, tx db.TenantTx) error {
		numbers := make([]int32, len(variants))
		for i, v := range variants {
			numbers[i] = v.Version
		}
		versions, err := findVersionIDs(ctx, tx, VersionIDsParams{
			TenantID: c.TenantID, ProjectID: p.ProjectID, PromptID: p.PromptID, Versions: numbers,
		})
		if err != nil {
			return err
		}
		live, err := liveRollout(ctx, tx, ListRolloutsParams{
			TenantID: c.TenantID, ProjectID: p.ProjectID, PromptID: p.PromptID, EnvironmentID: p.EnvironmentID,
		})
		if err != nil {
			return err
		}
		out, err = addRollout(ctx, tx, InsertRolloutParams{
			TenantID: c.TenantID, ProjectID: p.ProjectID, PromptID: p.PromptID, EnvironmentID: p.EnvironmentID,
			Seed: seedFor(live, variants), CreatedBy: c.AuditRef(),
		}, versions, variants)
		return err
	})
	return out, err
}

// Rollouts returns the publications of a prompt in an environment, newest first: the first one is live.
func (s *Service) Rollouts(ctx context.Context, c tenant.Context, p Publication) (out []Rollout, err error) {
	if err := onPrompt(p.PromptID); err != nil {
		return nil, err
	}
	here := inEnvironment(c.TenantID, p.ProjectID, p.EnvironmentID)
	err = s.inProject(ctx, c, p.ProjectID, true, func(ctx context.Context, tx db.TenantTx) error {
		if err := here(ctx, tx); err != nil {
			return err
		}
		if err := requirePrompt(ctx, tx, c.TenantID, p.ProjectID, p.PromptID); err != nil {
			return err
		}
		out, err = readRollouts(ctx, tx, ListRolloutsParams{
			TenantID: c.TenantID, ProjectID: p.ProjectID, PromptID: p.PromptID, EnvironmentID: p.EnvironmentID,
		})
		return err
	})
	return out, err
}
