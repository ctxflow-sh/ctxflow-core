// Package organizations serves the organizations, members and invitations of the instance: the
// organization operations of the browser session on /api/v1/auth/organization/*, with the rules of ctxflow on top
// (limits, the last owner, the deleted marker), and the organization operations of /api/v1 that are not a delete
// (the transfer of ownership and the preview of an invitation). The delete itself belongs to internal/purge.
package organizations

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// The statuses of the failures, as numbers: rules and services know no HTTP.
const (
	statusBadRequest   = 400
	statusUnauthorized = 401
	statusForbidden    = 403
	statusNotFound     = 404
	statusConflict     = 409
	statusServerError  = 500
)

// FailureError is an error: a status, a code (empty for a rule of ctxflow, which answers a
// message only) and a message.
type FailureError struct {
	Status  int
	Code    string
	Message string
}

// Error implements error.
func (f *FailureError) Error() string { return f.Message }

// messages are the messages of the codes of the organization plugin that this module answers.
var messages = map[string]string{
	"YOU_HAVE_REACHED_THE_MAXIMUM_NUMBER_OF_ORGANIZATIONS":                 "You have reached the maximum number of organizations",
	"ORGANIZATION_ALREADY_EXISTS":                                          "Organization already exists",
	"ORGANIZATION_SLUG_ALREADY_TAKEN":                                      "Organization slug already taken",
	"ORGANIZATION_NOT_FOUND":                                               "Organization not found",
	"USER_IS_NOT_A_MEMBER_OF_THE_ORGANIZATION":                             "User is not a member of the organization",
	"YOU_ARE_NOT_ALLOWED_TO_UPDATE_THIS_ORGANIZATION":                      "You are not allowed to update this organization",
	"NO_ACTIVE_ORGANIZATION":                                               "No active organization",
	"USER_IS_ALREADY_A_MEMBER_OF_THIS_ORGANIZATION":                        "User is already a member of this organization",
	"MEMBER_NOT_FOUND":                                                     "Member not found",
	"ROLE_NOT_FOUND":                                                       "Role not found",
	"YOU_CANNOT_LEAVE_THE_ORGANIZATION_AS_THE_ONLY_OWNER":                  "You cannot leave the organization as the only owner",
	"YOU_CANNOT_LEAVE_THE_ORGANIZATION_WITHOUT_AN_OWNER":                   "You cannot leave the organization without an owner",
	"YOU_ARE_NOT_ALLOWED_TO_DELETE_THIS_MEMBER":                            "You are not allowed to delete this member",
	"YOU_ARE_NOT_ALLOWED_TO_INVITE_USERS_TO_THIS_ORGANIZATION":             "You are not allowed to invite users to this organization",
	"USER_IS_ALREADY_INVITED_TO_THIS_ORGANIZATION":                         "User is already invited to this organization",
	"INVITATION_NOT_FOUND":                                                 "Invitation not found",
	"YOU_ARE_NOT_THE_RECIPIENT_OF_THE_INVITATION":                          "You are not the recipient of the invitation",
	"EMAIL_VERIFICATION_REQUIRED_BEFORE_ACCEPTING_OR_REJECTING_INVITATION": "Email verification required before accepting or rejecting invitation",
	"EMAIL_VERIFICATION_REQUIRED_FOR_INVITATION":                           "Email verification required to view or list invitations for the session email",
	"YOU_ARE_NOT_ALLOWED_TO_CANCEL_THIS_INVITATION":                        "You are not allowed to cancel this invitation",
	"YOU_ARE_NOT_ALLOWED_TO_LIST_INVITATIONS":                              "You are not allowed to list invitations for this organization",
	"INVITER_IS_NO_LONGER_A_MEMBER_OF_THE_ORGANIZATION":                    "Inviter is no longer a member of the organization",
	"YOU_ARE_NOT_ALLOWED_TO_INVITE_USER_WITH_THIS_ROLE":                    "You are not allowed to invite a user with this role",
	"YOU_ARE_NOT_ALLOWED_TO_UPDATE_THIS_MEMBER":                            "You are not allowed to update this member",
	"INVITATION_LIMIT_REACHED":                                             "Invitation limit reached",
	"YOU_ARE_NOT_A_MEMBER_OF_THIS_ORGANIZATION":                            "You are not a member of this organization",
	"INVALID_EMAIL": "Invalid email",
	"UNAUTHORIZED":  "Unauthorized",
}

// refuse is the failure of a code, with the message of the code.
func refuse(status int, code string) *FailureError {
	return &FailureError{Status: status, Code: code, Message: messages[code]}
}

// refuseWith is a failure with a message of its own.
func refuseWith(status int, code, message string) *FailureError {
	return &FailureError{Status: status, Code: code, Message: message}
}

// Failures that carry a message only: the rules of ctxflow that run before the checks of the roles.
var (
	errForbidden       = &FailureError{Status: statusForbidden, Message: "Forbidden"}
	errOwnerOnly       = &FailureError{Status: statusForbidden, Message: "Only an owner can change or remove an owner."}
	errLastOwner       = &FailureError{Status: statusConflict, Message: "The organization needs at least one owner: transfer ownership first."}
	errOrgDeleted      = &FailureError{Status: statusForbidden, Message: "This organization was deleted."}
	errBadOrgName      = &FailureError{Status: statusBadRequest, Message: "The organization name must be 1-80 characters, without control characters."}
	errOneRole         = &FailureError{Status: statusBadRequest, Code: "VALIDATION_ERROR", Message: "[body.role] Invalid input: expected one role"}
	errMemberCap       = refuseWith(statusForbidden, "ORGANIZATION_MEMBERSHIP_LIMIT_REACHED", "Organization membership limit reached")
	errDeletionOff     = &FailureError{Status: statusNotFound, Code: "ORGANIZATION_DELETION_DISABLED", Message: "Organization deletion is disabled"}
	errUnauthenticated = refuse(statusUnauthorized, "UNAUTHORIZED")
	errOrgNotFound     = refuse(statusBadRequest, "ORGANIZATION_NOT_FOUND")
	errNoActive        = refuse(statusBadRequest, "NO_ACTIVE_ORGANIZATION")
	errMemberNotFound  = refuse(statusBadRequest, "MEMBER_NOT_FOUND")
	errNotMember       = refuse(statusForbidden, "USER_IS_NOT_A_MEMBER_OF_THE_ORGANIZATION")
)

// Tunables of the plugin, as ctxflow configures it.
const (
	// organizationLimit is the organizations a user can belong to.
	organizationLimit = 10
	// InvitationTTLSeconds is how long an invitation lives: 48 hours.
	invitationTTLSeconds = 172800
	// invitationLimit is the pending invitations of an organization.
	invitationLimit = 100
	// memberCap is the most members of an organization: at the cap no invitation is sent or accepted.
	memberCap = 100
	// listLimit is the default page of the member list.
	listLimit = 100
	// creatorRole is the role of who creates an organization.
	creatorRole = "owner"
)

// ParseRoleList splits a stored or requested role value ("admin,owner") into trimmed, non-empty role names.
func ParseRoleList(values ...string) []string {
	var out []string
	for _, v := range values {
		for r := range strings.SplitSeq(v, ",") {
			if r = strings.TrimSpace(r); r != "" {
				out = append(out, r)
			}
		}
	}
	return out
}

// higherRole is the role value of the two with more privilege; held when neither is above the other.
func higherRole(held, offered string) string {
	for _, role := range auth.Roles() {
		if slices.Contains(ParseRoleList(held), string(role)) {
			return held
		}
		if slices.Contains(ParseRoleList(offered), string(role)) {
			return offered
		}
	}
	return held
}

// isCreatorRole reports whether the role value holds the creator role.
func isCreatorRole(value string) bool { return slices.Contains(ParseRoleList(value), creatorRole) }

// knownRole reports whether a role is one of the static roles.
func knownRole(role string) bool {
	_, ok := auth.ParseRole(role)
	return ok
}

// unknownRoles are the roles that are not a static role.
func unknownRoles(roles []string) []string {
	var out []string
	for _, r := range roles {
		if !knownRole(r) {
			out = append(out, r)
		}
	}
	return out
}

// roleNotFound is the 400 for roles that do not exist: no code, the message starts with the code.
func roleNotFound(roles []string) *FailureError {
	return &FailureError{Status: statusBadRequest, Message: "ROLE_NOT_FOUND: " + strings.Join(roles, ", ")}
}

// mayDo reports whether any role of a stored role value allows the permission.
func mayDo(roleValue string, want auth.Permissions) bool {
	for _, name := range ParseRoleList(roleValue) {
		if role, ok := auth.ParseRole(name); ok && role.Allows(want) {
			return true
		}
	}
	return false
}

// canViewInvitations reports whether a role may see the invitations of an organization: an invitation id is a link, so
// only who may create invitations sees them.
func canViewInvitations(roleValue string) bool {
	return mayDo(roleValue, auth.Permissions{"invitation": {"create"}})
}

var nameForbidden = regexp.MustCompile(`[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]`)

// CheckOrganizationName trims the name and refuses one that is empty, over 80 characters or holds control characters.
func CheckOrganizationName(name string) (string, *FailureError) {
	trimmed := strings.TrimFunc(name, unicode.IsSpace)
	if n := utf8.RuneCountInString(trimmed); n < 1 || n > 80 || nameForbidden.MatchString(trimmed) {
		return "", errBadOrgName
	}
	return trimmed, nil
}

// invitationID is the shape of the id of an invitation: a long random string.
var invitationID = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

// IsInvitationID reports whether id can be the id of an invitation.
func IsInvitationID(id string) bool { return invitationID.MatchString(id) }

// memberRow is a member of an organization, as the last-owner rules read it.
type memberRow struct {
	ID     string
	UserID string
	Role   string
}

func (m memberRow) isOwner() bool { return isCreatorRole(m.Role) }

// grantsOwner reports whether a requested role value includes owner.
func grantsOwner(roles []string) bool {
	return slices.ContainsFunc(roles, isCreatorRole)
}

// memberChange is a change to the members of an organization, as the request states it.
type memberChange struct {
	path    string
	actorID string
	roles   []string
}

// Paths of the endpoints that change who belongs to an organization or with which role.
const (
	pathUpdateRole = "/organization/update-member-role"
	pathRemove     = "/organization/remove-member"
	pathLeave      = "/organization/leave"
)

// ownerStats finds the actor among the members and counts the owners.
func ownerStats(members []memberRow, actorID string) (actor *memberRow, owners int) {
	for i, m := range members {
		if m.UserID == actorID {
			actor = &members[i]
		}
		if m.isOwner() {
			owners++
		}
	}
	return actor, owners
}

// checkMemberChange enforces the last-owner and admin-owner rules before the checks of the roles, which answer 400
// or 401: 403 when an admin touches an owner or grants owner, 409 when the change would leave no owner. A target it
// does not find is left to the endpoint. target is nil when the request names none.
func checkMemberChange(c memberChange, members []memberRow, target *memberRow) *FailureError {
	actor, owners := ownerStats(members, c.actorID)
	switch {
	case actor == nil:
		return nil
	case c.path == pathLeave:
		if actor.isOwner() && owners <= 1 {
			return errLastOwner
		}
		return nil
	case target == nil:
		return nil
	}
	return checkTouch(c, *actor, *target, owners)
}

// checkTouch is the check of a change to a member that exists: the permission of the actor, who may touch an owner and
// the last owner.
func checkTouch(c memberChange, actor, target memberRow, owners int) *FailureError {
	want := auth.Permissions{"member": {"update"}}
	if c.path == pathRemove {
		want = auth.Permissions{"member": {"delete"}}
	}
	role, ok := auth.ParseRole(actor.Role)
	if !ok || !role.Allows(want) {
		return errForbidden
	}
	granting := grantsOwner(c.roles)
	if !actor.isOwner() && (target.isOwner() || granting) {
		return errOwnerOnly
	}
	keeps := c.path == pathUpdateRole && granting
	if target.isOwner() && !keeps && owners <= 1 {
		return errLastOwner
	}
	return nil
}

// transferParties are the two members of an ownership transfer.
type transferParties struct{ self, target memberRow }

// resolveTransferParties picks the caller and the target from the locked rows: 404 when either is missing or they are
// the same member, 403 when the caller is not an owner, 409 when the target already is one.
func resolveTransferParties(rows []memberRow, userID, memberID string) (transferParties, error) {
	var self, target *memberRow
	for i, r := range rows {
		if r.UserID == userID {
			self = &rows[i]
		}
		if r.ID == memberID {
			target = &rows[i]
		}
	}
	if self == nil || target == nil || self.ID == target.ID {
		return transferParties{}, apierr.NewNotFound("Member not found")
	}
	if self.Role != "owner" {
		return transferParties{}, apierr.NewForbidden("")
	}
	if target.Role == "owner" {
		return transferParties{}, apierr.NewConflict("That member is already an owner")
	}
	return transferParties{self: *self, target: *target}, nil
}

// visibleInvitations hides the invitations to the creator role from a member who is not one.
func visibleInvitations(list []Invitation, memberRole string) []Invitation {
	if isCreatorRole(memberRole) {
		return list
	}
	return slicesx.Filter(list, func(i Invitation) bool { return !isCreatorRole(ptrx.Or(i.Role)) })
}
