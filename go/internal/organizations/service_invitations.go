package organizations

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// emailPattern is the check of the shape of an email.
var emailPattern = regexp.MustCompile(`^(?:[A-Za-z0-9_'+\-]+(?:\.[A-Za-z0-9_'+\-]+)*)@(?:[A-Za-z0-9](?:[A-Za-z0-9\-]*[A-Za-z0-9])?\.)+[A-Za-z]{2,}$`)

var (
	errInvitationNotFound = refuse(statusBadRequest, "INVITATION_NOT_FOUND")
	errInviteRole         = refuse(statusForbidden, "YOU_ARE_NOT_ALLOWED_TO_INVITE_USER_WITH_THIS_ROLE")
)

// InviteInput is the body of invite-member.
type InviteInput struct {
	Email          string
	Roles          []string
	OrganizationID string
	Resend         bool
}

// invited is a new or extended invitation with its organization.
type invited struct {
	inv Invitation
	org Organization
}

// Invite creates an invitation (or extends the pending one, with Resend) and sends the mail. An invitation holds a
// member seat while it is pending.
func (s *Service) Invite(ctx context.Context, c Caller, in InviteInput) (Invitation, error) {
	out, err := run(ctx, s, txmode.ReadWrite, func(ctx context.Context, tx db.Unscoped) (invited, error) {
		return s.invite(ctx, tx, c, in)
	})
	if err != nil {
		return Invitation{}, err
	}
	return out.inv, s.sendInvitation(ctx, out.inv, out.org)
}

func (s *Service) invite(ctx context.Context, tx db.Handle, c Caller, in InviteInput) (invited, error) {
	id := orgOf(c, in.OrganizationID)
	if id == "" {
		return invited{}, errOrgNotFound
	}
	email := strings.ToLower(in.Email)
	if !emailPattern.MatchString(email) {
		return invited{}, refuse(statusBadRequest, "INVALID_EMAIL")
	}
	inviter, err := lookup.Need[MemberUser](errMemberNotFound)(memberOf(ctx, tx, c.UserID, id))
	if err != nil {
		return invited{}, err
	}
	if !mayDo(inviter.Role, auth.Permissions{"invitation": {"create"}}) {
		return invited{}, refuse(statusForbidden, "YOU_ARE_NOT_ALLOWED_TO_INVITE_USERS_TO_THIS_ORGANIZATION")
	}
	roles, err := inviteRoles(inviter, in.Roles)
	if err != nil {
		return invited{}, err
	}
	org, existing, err := s.inviteTarget(ctx, tx, id, email, in.Resend)
	if err != nil {
		return invited{}, err
	}
	if err := assertUnderCap(ctx, tx, id); err != nil {
		return invited{}, err
	}
	if len(existing) > 0 {
		inv, err := s.resend(ctx, tx, inviter, existing[0])
		return invited{inv: inv, org: org}, err
	}
	inv, err := s.createInvitation(ctx, tx, c.UserID, id, email, roles[0])
	return invited{inv: inv, org: org}, err
}

// inviteRoles are the roles of an invitation: they must exist, and only an owner hands out the owner role.
func inviteRoles(inviter MemberUser, requested []string) ([]string, error) {
	roles := ParseRoleList(requested...)
	if len(roles) == 0 {
		return nil, refuse(statusBadRequest, "ROLE_NOT_FOUND")
	}
	if len(roles) > 1 {
		return nil, errOneRole
	}
	if unknown := unknownRoles(roles); len(unknown) > 0 {
		return nil, roleNotFound(unknown)
	}
	if !isCreatorRole(inviter.Role) && grantsOwner(roles) {
		return nil, errInviteRole
	}
	return roles, nil
}

// inviteTarget checks that the email is not a member yet nor invited (unless resending), and returns the organization
// with the live pending invitations to the email.
func (s *Service) inviteTarget(ctx context.Context, tx db.Handle, orgID, email string, resend bool) (Organization, []Invitation, error) {
	if _, ok, err := memberByEmail(ctx, tx, orgID, email); err != nil || ok {
		if err == nil {
			err = refuse(statusBadRequest, "USER_IS_ALREADY_A_MEMBER_OF_THIS_ORGANIZATION")
		}
		return Organization{}, nil, err
	}
	existing, err := livePending(ctx, tx, orgID, email)
	if err == nil && len(existing) > 0 && !resend {
		err = refuse(statusBadRequest, "USER_IS_ALREADY_INVITED_TO_THIS_ORGANIZATION")
	}
	if err != nil {
		return Organization{}, nil, err
	}
	org, err := lookup.Need[Organization](errOrgNotFound)(orgByID(ctx, tx, orgID))
	return org, existing, err
}

// resend extends a pending invitation by the time an invitation lives.
func (s *Service) resend(ctx context.Context, tx db.Handle, inviter MemberUser, inv Invitation) (Invitation, error) {
	if !isCreatorRole(inviter.Role) && isCreatorRole(ptrx.Or(inv.Role)) {
		return Invitation{}, errInviteRole
	}
	inv.ExpiresAt = s.now().Add(invitationTTLSeconds * time.Second)
	return inv, prolongInvitation(ctx, tx, inv.ID, inv.ExpiresAt)
}

// createInvitation inserts an invitation, if the organization has room for another pending one and another member.
func (s *Service) createInvitation(ctx context.Context, tx db.Handle, inviterID, orgID, email, roles string) (Invitation, error) {
	pending, err := livePending(ctx, tx, orgID, "")
	if err != nil {
		return Invitation{}, err
	}
	if len(pending) >= invitationLimit {
		return Invitation{}, refuse(statusForbidden, "INVITATION_LIMIT_REACHED")
	}
	if err := s.assertRoom(ctx, tx, orgID, true); err != nil {
		return Invitation{}, err
	}
	invID, err := auth.NewID()
	if err != nil {
		return Invitation{}, err
	}
	return addInvitation(ctx, tx, InsertInvitationParams{
		ID: invID, OrganizationID: orgID, Email: email, Role: &roles, ExpiresAt: s.now().Add(invitationTTLSeconds * time.Second),
		CreatedAt: s.now(), InviterID: inviterID,
	})
}

// sendInvitation mails the link of an invitation. With no mail transport the invitation stays created and nothing is
// sent; the link is never logged.
func (s *Service) sendInvitation(ctx context.Context, inv Invitation, org Organization) error {
	if !s.mailer.Configured() {
		s.log.Info("auth: invitation created, no mail transport to send it")
		return nil
	}
	name := `"` + strings.Join(strings.Fields(org.Name), " ") + `"`
	url := strings.TrimSuffix(s.baseURL, "/") + "/accept-invitation/" + inv.ID
	err := s.mailer.Send(ctx, mail.Message{
		To:      strings.ToLower(inv.Email),
		Subject: "Invitation to join " + name + " on ctxflow",
		Text: fmt.Sprintf("You were invited to join %s on ctxflow as %s.\n\nAccept the invitation: %s\n\nThe invitation expires in 48 hours.",
			name, ptrx.Or(inv.Role), url),
	})
	if err != nil {
		s.log.Error("auth: could not send the invitation", "error", err.Error())
		return &FailureError{Status: statusServerError, Message: "We could not send the invitation email. Try again later."}
	}
	return nil
}

// recipient checks that the invitation is for the caller, and that the caller has a verified email.
func recipient(c Caller, inv Invitation, unverified string) error {
	if !strings.EqualFold(inv.Email, c.Email) {
		return refuse(statusForbidden, "YOU_ARE_NOT_THE_RECIPIENT_OF_THE_INVITATION")
	}
	if !c.EmailVerified {
		return refuse(statusForbidden, unverified)
	}
	return nil
}

const unverifiedAnswer = "EMAIL_VERIFICATION_REQUIRED_BEFORE_ACCEPTING_OR_REJECTING_INVITATION"

// live is the invitation with that id when it is pending and did not expire.
func (s *Service) live(ctx context.Context, tx db.Handle, id string) (Invitation, error) {
	inv, err := lookup.Need[Invitation](errInvitationNotFound)(invitationByID(ctx, tx, id))
	if err == nil && (inv.Status != "pending" || !inv.ExpiresAt.After(s.now())) {
		err = errInvitationNotFound
	}
	return inv, err
}

// Accepted is the answer of an accepted invitation.
type Accepted struct {
	Invitation Invitation
	Member     Member
}

// Accept joins the caller to the organization of an invitation sent to their email and makes it the active one of the
// session. A new member joins the seat the invitation already holds; a member (single sign-on made it one) needs none and
// gets the higher of its role and the invited one.
func (s *Service) Accept(ctx context.Context, c Caller, invitationID string) (Accepted, error) {
	return run(ctx, s, txmode.ReadWrite, func(ctx context.Context, tx db.Unscoped) (Accepted, error) {
		inv, err := s.live(ctx, tx, invitationID)
		if err == nil {
			err = recipient(c, inv, unverifiedAnswer)
		}
		if err != nil {
			return Accepted{}, err
		}
		join, err := s.seat(ctx, tx, c, inv)
		if err != nil {
			return Accepted{}, err
		}
		accepted, err := movePending(ctx, tx, inv.ID, "accepted", errInvitationNotFound)
		if err != nil {
			return Accepted{}, err
		}
		m, err := join()
		if err == nil {
			err = setActive(ctx, tx, c.SessionID, accepted.OrganizationID)
		}
		return Accepted{Invitation: accepted, Member: m}, err
	})
}

// seat checks that the caller can take the invitation and returns how: a new member needs an organization with room; a
// member needs none and gets the higher of its role and the invited one.
func (s *Service) seat(ctx context.Context, tx db.Handle, c Caller, inv Invitation) (func() (Member, error), error) {
	member, found, err := memberOf(ctx, tx, c.UserID, inv.OrganizationID)
	if err != nil {
		return nil, err
	}
	role := strings.Join(ParseRoleList(ptrx.Or(inv.Role)), ",")
	if !found {
		join := func() (Member, error) { return s.newMember(ctx, tx, inv.OrganizationID, c.UserID, role) }
		return join, s.assertJoinable(ctx, tx, inv.OrganizationID)
	}
	_, err = lookup.Need[Organization](errOrgNotFound)(orgByID(ctx, tx, inv.OrganizationID))
	return func() (Member, error) { return raiseRole(ctx, tx, member, role) }, err
}

// assertJoinable is the refusal of a new member: the organization exists and has room.
func (s *Service) assertJoinable(ctx context.Context, tx db.Handle, organizationID string) error {
	if _, err := lookup.Need[Organization](errOrgNotFound)(orgByID(ctx, tx, organizationID)); err != nil {
		return err
	}
	if err := assertUnderCap(ctx, tx, organizationID); err != nil {
		return err
	}
	return s.assertRoom(ctx, tx, organizationID, false)
}

// assertUnderCap is the refusal of one more member of an organization that is at the cap.
func assertUnderCap(ctx context.Context, tx db.Handle, organizationID string) error {
	n, err := countMembersOf(ctx, tx, organizationID)
	if err == nil && n >= memberCap {
		err = errMemberCap
	}
	return err
}

// raiseRole gives the member the invited role when it is higher than its own, and answers the member.
func raiseRole(ctx context.Context, tx db.Handle, old MemberUser, invited string) (Member, error) {
	m := Member{ID: old.ID, OrganizationID: old.OrganizationID, UserID: old.UserID, Role: old.Role, CreatedAt: old.CreatedAt}
	role := higherRole(old.Role, invited)
	if role == old.Role {
		return m, nil
	}
	m, _, err := setMemberRole(ctx, tx, old.ID, role)
	return m, err
}

// newMember inserts the membership and drops the OAuth grants an earlier membership left.
func (s *Service) newMember(ctx context.Context, tx db.Handle, organizationID, userID, role string) (Member, error) {
	memberID, err := auth.NewID()
	if err != nil {
		return Member{}, err
	}
	m, err := addMember(ctx, tx, InsertMemberParams{ID: memberID, OrganizationID: organizationID, UserID: userID, Role: role, CreatedAt: s.now()})
	if err != nil {
		return m, err
	}
	return m, revokeGrants(ctx, tx, userID, organizationID)
}

// EnsureMember makes the user a member with role, unless it is one: a member keeps its role. It is how an organization
// takes a person that its identity provider vouched for, in the transaction of the sign-in. An organization that cannot
// take one more member refuses with auth.ErrMembershipRefused.
func (s *Service) EnsureMember(ctx context.Context, tx db.Unscoped, organizationID, userID, role string) error {
	_, found, err := memberOf(ctx, tx, userID, organizationID)
	if err != nil || found {
		return err
	}
	if err := s.assertJoinable(ctx, tx, organizationID); err != nil {
		if isRefusal(err) {
			err = fmt.Errorf("%w: %w", auth.ErrMembershipRefused, err)
		}
		return err
	}
	_, err = s.newMember(ctx, tx, organizationID, userID, role)
	return err
}

// isRefusal tells a rule that says no (the organization is gone or full) from a failure.
func isRefusal(err error) bool {
	if _, ok := errors.AsType[*FailureError](err); ok {
		return true
	}
	refused, ok := errors.AsType[*apierr.Error](err)
	return ok && refused.Code == apierr.LimitExceeded
}

// Reject declines an invitation sent to the caller's email.
func (s *Service) Reject(ctx context.Context, c Caller, invitationID string) (Invitation, error) {
	return run(ctx, s, txmode.ReadWrite, func(ctx context.Context, tx db.Unscoped) (Invitation, error) {
		gone := refuseWith(statusBadRequest, "INVITATION_NOT_FOUND", "Invitation not found!")
		inv, err := lookup.Need[Invitation](gone)(invitationByID(ctx, tx, invitationID))
		if err == nil && inv.Status != "pending" {
			err = gone
		}
		if err == nil {
			err = recipient(c, inv, unverifiedAnswer)
		}
		if err == nil {
			_, err = lookup.Need[Organization](errOrgNotFound)(orgByID(ctx, tx, inv.OrganizationID))
		}
		if err != nil {
			return Invitation{}, err
		}
		return movePending(ctx, tx, inv.ID, "rejected", gone)
	})
}

// Cancel withdraws a pending invitation of an organization. Owners and admins only.
func (s *Service) Cancel(ctx context.Context, c Caller, invitationID string) (Invitation, error) {
	return run(ctx, s, txmode.ReadWrite, func(ctx context.Context, tx db.Unscoped) (Invitation, error) {
		inv, err := lookup.Need[Invitation](errInvitationNotFound)(invitationByID(ctx, tx, invitationID))
		if err != nil {
			return inv, err
		}
		m, err := lookup.Need[MemberUser](errMemberNotFound)(memberOf(ctx, tx, c.UserID, inv.OrganizationID))
		if err == nil && !mayDo(m.Role, auth.Permissions{"invitation": {"cancel"}}) {
			err = refuse(statusForbidden, "YOU_ARE_NOT_ALLOWED_TO_CANCEL_THIS_INVITATION")
		}
		if err == nil {
			_, err = lookup.Need[Organization](errOrgNotFound)(orgByID(ctx, tx, inv.OrganizationID))
		}
		if err != nil {
			return inv, err
		}
		return movePending(ctx, tx, inv.ID, "canceled", errInvitationNotFound)
	})
}

// InvitationDetail is an invitation with the name and slug of its organization and the email of its inviter.
type InvitationDetail struct {
	Invitation       Invitation
	OrganizationName string
	OrganizationSlug string
	InviterEmail     string
}

// GetInvitation returns a pending invitation sent to the caller's email.
func (s *Service) GetInvitation(ctx context.Context, c Caller, invitationID string) (InvitationDetail, error) {
	return run(ctx, s, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) (InvitationDetail, error) {
		inv, err := s.live(ctx, tx, invitationID)
		if err == nil {
			err = recipient(c, inv, "EMAIL_VERIFICATION_REQUIRED_FOR_INVITATION")
		}
		if err != nil {
			return InvitationDetail{}, err
		}
		org, err := lookup.Need[Organization](errOrgNotFound)(orgByID(ctx, tx, inv.OrganizationID))
		if err != nil {
			return InvitationDetail{}, err
		}
		email, err := lookup.Need[string](refuse(statusBadRequest, "INVITER_IS_NO_LONGER_A_MEMBER_OF_THE_ORGANIZATION"))(inviterEmail(ctx, tx, inv.InviterID, inv.OrganizationID))
		return InvitationDetail{Invitation: inv, OrganizationName: org.Name, OrganizationSlug: org.Slug, InviterEmail: email}, err
	})
}

// ListInvitations lists the invitations of an organization to a member who may create them.
func (s *Service) ListInvitations(ctx context.Context, c Caller, organizationID string) ([]Invitation, error) {
	return run(ctx, s, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) ([]Invitation, error) {
		id := orgOf(c, organizationID)
		if id == "" {
			return nil, refuseWith(statusBadRequest, "", "Organization ID is required")
		}
		m, err := lookup.Need[MemberUser](refuseWith(statusForbidden, "", "You are not a member of this organization"))(memberOf(ctx, tx, c.UserID, id))
		if err == nil && !canViewInvitations(m.Role) {
			err = refuse(statusForbidden, "YOU_ARE_NOT_ALLOWED_TO_LIST_INVITATIONS")
		}
		if err != nil {
			return nil, err
		}
		all, err := invitationsOf(ctx, tx, id)
		return visibleInvitations(all, m.Role), err
	})
}

// ListUserInvitations lists the pending invitations sent to the caller's email.
func (s *Service) ListUserInvitations(ctx context.Context, c Caller) ([]ListUserInvitationsRow, error) {
	if !c.EmailVerified {
		return nil, refuse(statusForbidden, "EMAIL_VERIFICATION_REQUIRED_FOR_INVITATION")
	}
	return run(ctx, s, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) ([]ListUserInvitationsRow, error) {
		return invitationsTo(ctx, tx, strings.ToLower(c.Email))
	})
}

// InvitationPreview is what a pending invitation says to the holder of its id.
type InvitationPreview = GetInvitationPreviewRow

// Preview is what a pending invitation says to whoever holds its id; 404 for anything that is not a live invitation.
func (s *Service) Preview(ctx context.Context, id string) (InvitationPreview, error) {
	if !IsInvitationID(id) {
		return InvitationPreview{}, apierr.NewNotFound("Invitation not found")
	}
	return run(ctx, s, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) (InvitationPreview, error) {
		return lookup.Need[InvitationPreview](apierr.NewNotFound("Invitation not found"))(invitationPreview(ctx, tx, id))
	})
}
