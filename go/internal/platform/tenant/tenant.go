// Package tenant holds the request context of a caller: the tenant it belongs to and, for a key limited to one
// project, that project. Transport builds it from the session or the key; services take it.
package tenant

// Context is who is calling.
type Context struct {
	// TenantID is the organization the caller belongs to.
	TenantID string
	// ProjectID limits the caller to one project (a service key); empty means every project of the tenant.
	ProjectID string
}

// CanSee reports whether the caller may address projectID: always when it is not limited to one project.
func (c Context) CanSee(projectID string) bool {
	return c.ProjectID == "" || c.ProjectID == projectID
}
