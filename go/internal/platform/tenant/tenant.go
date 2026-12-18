// Package tenant holds the request context of a caller: the tenant it belongs to and, for a key limited to one
// project, that project. Transport builds it from the session or the key; services take it.
package tenant

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// Context is who is calling.
type Context struct {
	// TenantID is the organization the caller belongs to.
	TenantID string
	// ProjectID limits the caller to one project (a service key); empty means every project of the tenant.
	ProjectID string
	// Role is the role of the caller in TenantID.
	Role string
	// UserID is the signed-in user (a session, or a personal token acting as its owner); empty for a service key.
	UserID string
	// ServiceKeyID is the id of the service key; empty for a user.
	ServiceKeyID string
}

// From builds the Context of the caller a guard yielded.
func From(t guard.Tenant) Context {
	c := Context{TenantID: t.TenantID, ProjectID: t.ProjectID, Role: t.Role}
	if t.Actor.Kind == guard.ActorUser {
		c.UserID = t.Actor.ID
	} else {
		c.ServiceKeyID = t.Actor.ID
	}
	return c
}

// CanSee reports whether the caller may address projectID: always when it is not limited to one project.
func (c Context) CanSee(projectID string) bool {
	return c.ProjectID == "" || c.ProjectID == projectID
}

// AuditRef is who did it, as text for an audit column with no foreign key: the user id, or "service:<key id>" for a
// service key, so a trail never loses the author.
func (c Context) AuditRef() string {
	if c.UserID != "" {
		return c.UserID
	}
	return "service:" + c.ServiceKeyID
}

// ActorUserID is the user id of the actor, or nil for a service key: for a nullable column that references the user.
func (c Context) ActorUserID() *string {
	if c.UserID == "" {
		return nil
	}
	return &c.UserID
}

// InProject is the transaction options of a use case on one project of the caller's tenant: a caller limited to
// another project does not see it.
func (c Context) InProject(projectID string) db.Options {
	return db.Options{ProjectID: projectID, LimitProjectID: c.ProjectID}
}
