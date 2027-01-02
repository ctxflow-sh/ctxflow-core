// Package prompts manages the prompts of a project: their versions and what each environment serves.
package prompts

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/pagecursor"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/projectscope"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/textx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// Service holds the use cases of the prompts.
type Service struct {
	pool  *db.Pool
	trail audit.Source
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool, trail audit.Source) *Service {
	return &Service{pool: pool, trail: trail}
}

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

// inPrompt runs fn in the scope of the project. An id the database cannot hold is NOT_FOUND before any transaction: no
// prompt has it.
func (s *Service) inPrompt(ctx context.Context, c tenant.Context, projectID, promptID string, snapshot bool,
	fn func(context.Context, db.TenantTx) error,
) error {
	if !textx.IsStorable(promptID) {
		return apierr.NewNotFound(promptNotFoundMessage)
	}
	return projectscope.Run(ctx, s.pool, c, projectID, snapshot, fn)
}

// List returns the prompts of a project by name; the archived ones only on request.
func (s *Service) List(ctx context.Context, c tenant.Context, projectID string, includeArchived bool) (out []Prompted, err error) {
	err = projectscope.Run(ctx, s.pool, c, projectID, true, func(ctx context.Context, tx db.TenantTx) error {
		out, err = readPrompts(ctx, tx, ListPromptsParams{TenantID: c.TenantID, ProjectID: projectID, IncludeArchived: includeArchived})
		return err
	})
	return out, err
}

// Get returns one prompt.
func (s *Service) Get(ctx context.Context, c tenant.Context, projectID, promptID string) (out Prompted, err error) {
	err = s.inPrompt(ctx, c, projectID, promptID, true, func(ctx context.Context, tx db.TenantTx) error {
		out, err = readPrompt(ctx, tx, c.TenantID, projectID, promptID)
		return err
	})
	return out, err
}

// Create adds a prompt with its first version. It publishes nothing.
func (s *Service) Create(ctx context.Context, c tenant.Context, projectID string, n NewPrompt) (out Prompted, err error) {
	if err := checkStorable(textField{"description", n.Description}, textField{"text", n.Text}, textField{"note", n.Note}); err != nil {
		return out, err
	}
	id := uuid.NewString()
	err = projectscope.Run(ctx, s.pool, c, projectID, false, func(ctx context.Context, tx db.TenantTx) error {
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
		if err := checkStorable(textField{"description", *p.Description}); err != nil {
			return out, err
		}
	}
	err = s.inPrompt(ctx, c, projectID, promptID, false, func(ctx context.Context, tx db.TenantTx) error {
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

// Versions returns a page of the versions of a prompt, newest first.
func (s *Service) Versions(ctx context.Context, c tenant.Context, ref PromptRef, page pagecursor.Request,
) (out pagecursor.Page[PromptVersion], err error) {
	before, err := versionsBefore(ref.PromptID, page.Cursor)
	if err != nil {
		return out, err
	}
	err = s.inPrompt(ctx, c, ref.ProjectID, ref.PromptID, true, func(ctx context.Context, tx db.TenantTx) error {
		if err := requirePrompt(ctx, tx, c.TenantID, ref.ProjectID, ref.PromptID); err != nil {
			return err
		}
		rows, err := readVersions(ctx, tx, ListVersionsParams{
			TenantID: c.TenantID, ProjectID: ref.ProjectID, PromptID: ref.PromptID, BeforeVersion: before,
			RowLimit: wire.Int32(page.Limit + 1),
		})
		out = pagecursor.Cut(rows, page.Limit, versionCursor)
		return err
	})
	return out, err
}

// lockActive locks a prompt that takes new versions and publications until the transaction ends.
func lockActive(ctx context.Context, tx db.TenantTx, tenantID, projectID, promptID string) (Prompt, error) {
	p, err := lockPromptRow(ctx, tx, tenantID, projectID, promptID)
	if err == nil && p.ArchivedAt != nil {
		err = apierr.NewConflict(archivedMessage)
	}
	return p, err
}

// CreateVersion adds the next version of a prompt. It publishes nothing.
func (s *Service) CreateVersion(ctx context.Context, c tenant.Context, projectID, promptID string, n NewVersion) (out PromptVersion, err error) {
	if err := checkStorable(textField{"text", n.Text}, textField{"note", n.Note}); err != nil {
		return out, err
	}
	err = s.inPrompt(ctx, c, projectID, promptID, false, func(ctx context.Context, tx db.TenantTx) error {
		if _, err := lockActive(ctx, tx, c.TenantID, projectID, promptID); err != nil {
			return err
		}
		out, err = addVersion(ctx, tx, InsertVersionParams{
			TenantID: c.TenantID, ProjectID: projectID, PromptID: promptID, Text: n.Text, Note: n.Note, CreatedBy: c.AuditRef(),
		})
		return err
	})
	return out, err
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
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return out, err
	}
	err = s.inPrompt(ctx, c, p.ProjectID, p.PromptID, false, func(ctx context.Context, tx db.TenantTx) error {
		if err := requireEnvironment(ctx, tx, c.TenantID, p.ProjectID, p.EnvironmentID); err != nil {
			return err
		}
		prompt, err := lockActive(ctx, tx, c.TenantID, p.ProjectID, p.PromptID)
		if err != nil {
			return err
		}
		versions, err := findVersionIDs(ctx, tx, VersionIDsParams{
			TenantID: c.TenantID, ProjectID: p.ProjectID, PromptID: p.PromptID,
			Versions: slicesx.Map(variants, func(v Variant) int32 { return v.Version }),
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
		if err != nil {
			return err
		}
		e := audit.Event{
			Action: audit.PromptPublished, ProjectID: p.ProjectID, EnvironmentID: p.EnvironmentID,
			TargetID: p.PromptID, TargetLabel: prompt.Name, After: publicationFields(variants),
		}
		if live != nil {
			e.Before = publicationFields(live.Variants)
		}
		return rec.Record(ctx, tx, e)
	})
	return out, err
}

// Rollouts returns a page of the publications of a prompt in an environment, newest first: the first one of the first
// page is live.
func (s *Service) Rollouts(ctx context.Context, c tenant.Context, p Publication, page pagecursor.Request,
) (out pagecursor.Page[Rollout], err error) {
	before, err := rolloutsBefore(p, page.Cursor)
	if err != nil {
		return out, err
	}
	err = s.inPrompt(ctx, c, p.ProjectID, p.PromptID, true, func(ctx context.Context, tx db.TenantTx) error {
		if err := requireEnvironment(ctx, tx, c.TenantID, p.ProjectID, p.EnvironmentID); err != nil {
			return err
		}
		if err := requirePrompt(ctx, tx, c.TenantID, p.ProjectID, p.PromptID); err != nil {
			return err
		}
		rows, err := readRollouts(ctx, tx, ListRolloutsParams{
			TenantID: c.TenantID, ProjectID: p.ProjectID, PromptID: p.PromptID, EnvironmentID: p.EnvironmentID,
			BeforeAt: before, RowLimit: wire.Int32(page.Limit + 1),
		})
		out = pagecursor.Cut(rows, page.Limit, func(r Rollout) string { return rolloutCursor(p, r) })
		return err
	})
	return out, err
}

// publicationFields is what the audit trail holds of a publication.
func publicationFields(variants []Variant) audit.PublicationFields {
	return audit.PublicationFields{Variants: slicesx.Map(variants, func(v Variant) audit.VariantFields { return audit.VariantFields(v) })}
}
