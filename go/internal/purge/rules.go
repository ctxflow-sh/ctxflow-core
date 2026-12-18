package purge

import (
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// GraceDays is how long a deleted environment or project is kept before the sweep deletes it for good. The database
// enforces the same value (ctxflow_purge_grace()); this copy is for the time a delete answers with.
const GraceDays = 7

// Scope is what is deleted.
type Scope string

// The scopes.
const (
	ScopeEnvironment  Scope = "environment"
	ScopeProject      Scope = "project"
	ScopeOrganization Scope = "organization"
)

// Target names what a delete acts on. The tenant is always the caller's, never from the client. EnvironmentID is empty
// for a project.
type Target struct {
	TenantID      string
	ProjectID     string
	EnvironmentID string
}

// GraceEnd is when the grace period of something deleted or requested at t ends.
func GraceEnd(t time.Time) time.Time {
	return t.Add(GraceDays * 24 * time.Hour)
}

// notFound is the 404 of a target that is missing or already deleted.
func notFound(scope Scope) *apierr.Error {
	switch scope {
	case ScopeEnvironment:
		return apierr.NewNotFound("Environment not found")
	case ScopeOrganization:
		return apierr.NewNotFound("Organization not found")
	}
	return apierr.NewNotFound("Project not found")
}

// refusal is what a status of ctxflow_cancel_deletion or ctxflow_expedite_deletion means for the caller, when it is not
// a success.
func refusal(restore bool, status string, scope Scope) error {
	switch status {
	case "forbidden":
		return apierr.NewForbidden("Forbidden")
	case "not_pending":
		return notFound(scope)
	case "parent_deleted":
		parent, of := "project", "environment"
		if scope != ScopeEnvironment {
			parent, of = "organization", "project"
		}
		if restore {
			return apierr.NewConflict("The " + parent + " of this " + of + " is deleted: restore the " + parent + " first")
		}
		return apierr.NewConflict("The " + parent + " of this " + of + " is deleted: delete the " + parent + " now instead")
	case "purge_started":
		return apierr.NewConflict("The grace period is over or the purge has started: it cannot be undone")
	}
	return apierr.New(apierr.Internal, "unknown deletion status "+status)
}

// assertRestored is nil for the status "restored" and the refusal of any other.
func assertRestored(scope Scope, status string) error {
	if status == "restored" {
		return nil
	}
	return refusal(true, status, scope)
}

// assertExpedited is nil for the status "expedited" and the refusal of any other.
func assertExpedited(scope Scope, status string) error {
	if status == "expedited" {
		return nil
	}
	return refusal(false, status, scope)
}

// rotate returns list starting at minute mod len(list), so each element leads a sweep in turn and a cut run never
// starves the end of the list.
func rotate[T any](list []T, minute int64) []T {
	if len(list) == 0 {
		return nil
	}
	start := int(minute % int64(len(list)))
	return append(append([]T{}, list[start:]...), list[:start]...)
}
