package purge

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// deletion is a step of the life of a deletion, as the audit trail names it in each scope.
type deletion struct{ organization, project, environment audit.Action }

var (
	deleted   = deletion{audit.OrganizationDeleted, audit.ProjectDeleted, audit.EnvironmentDeleted}
	restored  = deletion{audit.OrganizationRestored, audit.ProjectRestored, audit.EnvironmentRestored}
	purgeSoon = deletion{audit.OrganizationPurgeRequested, audit.ProjectPurgeRequested, audit.EnvironmentPurgeRequested}
)

// eventOf is the audit event of a step on the target, named name.
func eventOf(d deletion, scope Scope, t Target, name string) audit.Event {
	e := audit.Event{Action: d.organization, TargetID: t.TenantID, TargetLabel: name}
	switch scope {
	case ScopeProject:
		e.Action, e.ProjectID, e.TargetID = d.project, t.ProjectID, t.ProjectID
	case ScopeEnvironment:
		e.Action, e.ProjectID, e.EnvironmentID, e.TargetID = d.environment, t.ProjectID, t.EnvironmentID, t.EnvironmentID
	case ScopeOrganization:
	}
	// A delete says what was there; a restore and a purge request change no field.
	if d == deleted {
		e.Before = audit.NameFields{Name: name}
	}
	return e
}

// targetName is the name of a live target; it narrows the transaction to the project of the target.
func targetName(ctx context.Context, tx db.TenantTx, scope Scope, t Target) (string, error) {
	if t.ProjectID != "" {
		if err := tx.InProject(ctx, t.ProjectID); err != nil {
			return "", err
		}
	}
	return readTargetName(ctx, tx, scope, t)
}

// pendingName is the name of a target in its grace period: an organization is still readable, a project or an
// environment is only listed.
func pendingName(ctx context.Context, tx db.TenantTx, scope Scope, t Target) (string, error) {
	if scope == ScopeOrganization {
		return readTargetName(ctx, tx, scope, t)
	}
	projectID := ""
	id := t.ProjectID
	if scope == ScopeEnvironment {
		projectID, id = t.ProjectID, t.EnvironmentID
	}
	list, err := listPending(ctx, tx, scope, t.TenantID, projectID)
	for _, p := range list {
		if p.ID == id {
			return p.Name, err
		}
	}
	return "", err
}
