package organizations

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
)

// RoleCounts is a count of members by role. On the wire it is an object keyed by role (a role with no member may be
// absent), not an open map, so the document names the roles.
type RoleCounts map[string]int64

// Schema is the object with one optional non-negative integer per role and no other key.
func (RoleCounts) Schema(api.Registry) *api.Schema {
	zero := 0.0
	props := map[string]*api.Schema{}
	for _, r := range auth.Roles() {
		props[string(r)] = &api.Schema{Type: "integer", Minimum: &zero}
	}
	no := false
	return &api.Schema{Type: "object", Properties: props, AdditionalProperties: no}
}
