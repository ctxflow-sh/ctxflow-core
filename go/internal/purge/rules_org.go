package purge

import (
	"fmt"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// OrganizationRef is an organization by id and name.
type OrganizationRef struct {
	ID   string
	Name string
}

// BlockingOrganization is an organization whose only owner is the user, with other members: it blocks their account
// delete.
type BlockingOrganization struct {
	OrganizationRef
	// Members counts every member, the user included.
	Members int64
	// Others are the other members by role.
	Others map[string]int64
}

// AccountOrganizations are the organizations of a user that an account delete touches.
type AccountOrganizations struct {
	// Alone are those where the user is the only member: they go with the account.
	Alone []OrganizationRef
	// Blocking are those where the user is the only owner and others are members.
	Blocking []BlockingOrganization
}

// orgRoles are the roles an organization member can hold.
var orgRoles = map[string]bool{"owner": true, "admin": true, "member": true, "viewer": true}

// CountByRole counts role values by role; a stored role may be comma-separated, and its first role counts. A value
// whose first role is not a known role is not counted.
func CountByRole(values []string) map[string]int64 {
	counts := map[string]int64{}
	for _, v := range values {
		first, _, _ := strings.Cut(v, ",")
		if orgRoles[first] {
			counts[first]++
		}
	}
	return counts
}

// AssertAccountDeletable is a 409 when the account is the only owner of an organization that has other members.
func AssertAccountDeletable(found AccountOrganizations) error {
	if len(found.Blocking) == 0 {
		return nil
	}
	list := make([]string, len(found.Blocking))
	for i, o := range found.Blocking {
		list[i] = fmt.Sprintf("%s (%d members)", o.Name, o.Members)
	}
	return apierr.NewConflict(fmt.Sprintf("You are the only owner of %s. Transfer the owner role or delete the organization first.", strings.Join(list, ", ")))
}

// lastOwnerError is the 409 of a delete that would leave an organization without an owner (member_keep_owner).
func lastOwnerError() *apierr.Error {
	return apierr.NewConflict("An organization would be left without an owner. Transfer the owner role or delete the organization first.")
}
