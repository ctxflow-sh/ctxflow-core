package organizations

import (
	"context"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// ownersOf counts the members that hold the creator role.
func ownersOf(ctx context.Context, tx db.Handle, organizationID string) (int, error) {
	list, err := listMembersOf(ctx, tx, organizationID, allMembers, 0)
	n := 0
	for _, m := range list {
		if isCreatorRole(m.Role) {
			n++
		}
	}
	return n, err
}

// MemberList is a page of the members of an organization.
type MemberList struct {
	Members []MemberUser
	Total   int64
}

// ListMembers lists the members of an organization the caller belongs to.
func (s *Service) ListMembers(ctx context.Context, c Caller, ref OrgRef, limit, offset int32) (MemberList, error) {
	return run(ctx, s, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) (MemberList, error) {
		id, err := s.memberOrg(ctx, tx, c, ref)
		if err != nil {
			return MemberList{}, err
		}
		if limit <= 0 {
			limit = listLimit
		}
		members, err := listMembersOf(ctx, tx, id, limit, offset)
		if err != nil {
			return MemberList{}, err
		}
		total, err := countMembersOf(ctx, tx, id)
		return MemberList{Members: members, Total: total}, err
	})
}

// memberOrg is the organization a request names, which the caller must belong to.
func (s *Service) memberOrg(ctx context.Context, tx db.Handle, c Caller, ref OrgRef) (string, error) {
	id, err := orgRefID(ctx, tx, c, ref)
	if err != nil {
		return "", err
	}
	if id == "" {
		return "", errNoActive
	}
	_, err = lookup.Need[MemberUser](refuse(statusForbidden, "YOU_ARE_NOT_A_MEMBER_OF_THIS_ORGANIZATION"))(memberOf(ctx, tx, c.UserID, id))
	return id, err
}

// ActiveMember is the membership of the caller in the active organization of the session.
func (s *Service) ActiveMember(ctx context.Context, c Caller) (MemberUser, error) {
	return run(ctx, s, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) (MemberUser, error) {
		if c.ActiveOrganizationID == "" {
			return MemberUser{}, errNoActive
		}
		return lookup.Need[MemberUser](errMemberNotFound)(memberOf(ctx, tx, c.UserID, c.ActiveOrganizationID))
	})
}

// ActiveMemberRole is the role of the caller, or of another user (userID) of an organization the caller belongs to.
func (s *Service) ActiveMemberRole(ctx context.Context, c Caller, ref OrgRef, userID string) (string, error) {
	return run(ctx, s, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) (string, error) {
		id, err := s.memberOrg(ctx, tx, c, ref)
		if err != nil {
			return "", err
		}
		who := userID
		if who == "" {
			who = c.UserID
		}
		m, err := lookup.Need[MemberUser](refuse(statusForbidden, "YOU_ARE_NOT_A_MEMBER_OF_THIS_ORGANIZATION"))(memberOf(ctx, tx, who, id))
		return m.Role, err
	})
}

// UpdateRoleInput is the body of update-member-role.
type UpdateRoleInput struct {
	OrganizationID string
	MemberID       string
	Roles          []string
}

// UpdateMemberRole sets the roles of a member of an organization.
func (s *Service) UpdateMemberRole(ctx context.Context, c Caller, in UpdateRoleInput) (Member, error) {
	roles := ParseRoleList(in.Roles...)
	if len(roles) == 0 {
		return Member{}, &FailureError{Status: statusBadRequest, Code: "BAD_REQUEST", Message: "Bad Request"}
	}
	if len(roles) > 1 {
		return Member{}, errOneRole
	}
	org := orgOf(c, in.OrganizationID)
	if org == "" {
		return Member{}, errNoActive
	}
	return runAudited(ctx, s, org, c.UserID, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder) (Member, error) {
		id, self, err := callerMember(ctx, tx, c, in.OrganizationID)
		if err != nil {
			return Member{}, err
		}
		target, err := s.roleTarget(ctx, tx, self, in.MemberID, id)
		if err != nil {
			return Member{}, err
		}
		if err := s.checkRoleChange(ctx, tx, id, self, target, roles); err != nil {
			return Member{}, err
		}
		m, err := lookup.Need[Member](errMemberNotFound)(setMemberRole(ctx, tx, in.MemberID, strings.Join(roles, ",")))
		if err != nil {
			return Member{}, err
		}
		after := target
		after.Role = m.Role
		e := memberEvent(audit.MemberRoleUpdated, target)
		e.Before, e.After = memberFields(target), memberFields(after)
		return m, rec.Record(ctx, tx, e)
	})
}

// callerMember is the organization a request names (the active one by default) and the caller's membership in it.
func callerMember(ctx context.Context, tx db.Handle, c Caller, organizationID string) (string, MemberUser, error) {
	id := orgOf(c, organizationID)
	if id == "" {
		return "", MemberUser{}, errNoActive
	}
	self, err := lookup.Need[MemberUser](errMemberNotFound)(memberOf(ctx, tx, c.UserID, id))
	return id, self, err
}

// roleTarget is the member whose role changes: the caller, or another member of the same organization.
func (s *Service) roleTarget(ctx context.Context, tx db.Handle, self MemberUser, memberID, organizationID string) (MemberUser, error) {
	target := self
	if self.ID != memberID {
		var err error
		if target, err = lookup.Need[MemberUser](errMemberNotFound)(memberByID(ctx, tx, memberID)); err != nil {
			return target, err
		}
	}
	if target.OrganizationID != organizationID {
		return target, refuse(statusForbidden, "YOU_ARE_NOT_ALLOWED_TO_UPDATE_THIS_MEMBER")
	}
	return target, nil
}

// checkRoleChange applies the checks of the roles to a change of role: who may touch an owner, the last owner, the
// permission and the roles that exist.
func (s *Service) checkRoleChange(ctx context.Context, tx db.Handle, organizationID string, self, target MemberUser, roles []string) error {
	updaterOwner := isCreatorRole(self.Role)
	setsOwner := grantsOwner(roles)
	if (isCreatorRole(target.Role) || setsOwner) && !updaterOwner {
		return refuse(statusForbidden, "YOU_ARE_NOT_ALLOWED_TO_UPDATE_THIS_MEMBER")
	}
	if updaterOwner && self.ID == target.ID && !setsOwner {
		n, err := ownersOf(ctx, tx, organizationID)
		if err != nil {
			return err
		}
		if n <= 1 {
			return refuse(statusBadRequest, "YOU_CANNOT_LEAVE_THE_ORGANIZATION_WITHOUT_AN_OWNER")
		}
	}
	if !updaterOwner && !mayDo(self.Role, auth.Permissions{"member": {"update"}}) {
		return refuse(statusForbidden, "YOU_ARE_NOT_ALLOWED_TO_UPDATE_THIS_MEMBER")
	}
	if unknown := unknownRoles(roles); len(unknown) > 0 {
		f := roleNotFound(unknown)
		f.Code = "ROLE_NOT_FOUND"
		return f
	}
	_, err := lookup.Need[Organization](errOrgNotFound)(orgByID(ctx, tx, organizationID))
	return err
}

// RemoveMember removes a member (by member id or email) from an organization; their OAuth grants there go with it.
func (s *Service) RemoveMember(ctx context.Context, c Caller, organizationID, idOrEmail string) (Member, error) {
	org := orgOf(c, organizationID)
	if org == "" {
		return Member{}, errNoActive
	}
	return runAudited(ctx, s, org, c.UserID, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder) (Member, error) {
		id, self, err := callerMember(ctx, tx, c, organizationID)
		if err != nil {
			return Member{}, err
		}
		target, err := s.removeTarget(ctx, tx, id, idOrEmail)
		if err != nil {
			return Member{}, err
		}
		if err := s.checkRemoval(ctx, tx, id, self, target); err != nil {
			return Member{}, err
		}
		removed := Member{ID: target.ID, OrganizationID: target.OrganizationID, UserID: target.UserID, Role: target.Role, CreatedAt: target.CreatedAt}
		if err := s.drop(ctx, tx, c, target); err != nil {
			return Member{}, err
		}
		e := memberEvent(audit.MemberRemoved, target)
		e.Before = memberFields(target)
		return removed, rec.Record(ctx, tx, e)
	})
}

// drop deletes a membership, clears the active organization of the session of whoever removed themselves, and
// revokes the OAuth grants of the member there.
func (s *Service) drop(ctx context.Context, tx db.Handle, c Caller, target MemberUser) error {
	if err := deleteMemberRow(ctx, tx, target.ID); err != nil {
		return err
	}
	if target.UserID == c.UserID && c.ActiveOrganizationID == target.OrganizationID {
		if err := setActive(ctx, tx, c.SessionID, ""); err != nil {
			return err
		}
	}
	return revokeGrants(ctx, tx, target.UserID, target.OrganizationID)
}

// removeTarget finds the member to remove by email in the organization, or by member id.
func (s *Service) removeTarget(ctx context.Context, tx db.Handle, organizationID, idOrEmail string) (MemberUser, error) {
	if strings.Contains(idOrEmail, "@") {
		return lookup.Need[MemberUser](errMemberNotFound)(memberByEmail(ctx, tx, organizationID, idOrEmail))
	}
	return lookup.Need[MemberUser](errMemberNotFound)(memberByID(ctx, tx, idOrEmail))
}

// checkRemoval applies the checks of a removal: the organization of the member, then the last owner and the permission.
func (s *Service) checkRemoval(ctx context.Context, tx db.Handle, organizationID string, self, target MemberUser) error {
	if target.OrganizationID != organizationID {
		return errMemberNotFound
	}
	if isCreatorRole(target.Role) {
		if err := s.assertNotLastOwner(ctx, tx, organizationID, isCreatorRole(self.Role)); err != nil {
			return err
		}
	}
	if !mayDo(self.Role, auth.Permissions{"member": {"delete"}}) {
		return refuse(statusUnauthorized, "YOU_ARE_NOT_ALLOWED_TO_DELETE_THIS_MEMBER")
	}
	_, err := lookup.Need[Organization](errOrgNotFound)(orgByID(ctx, tx, organizationID))
	return err
}

// assertNotLastOwner is the 400 of an owner that is the last one, or of a removal of an owner by who is not one.
func (s *Service) assertNotLastOwner(ctx context.Context, tx db.Handle, organizationID string, actorOwner bool) error {
	n := 0
	if actorOwner {
		var err error
		if n, err = ownersOf(ctx, tx, organizationID); err != nil {
			return err
		}
	}
	if !actorOwner || n <= 1 {
		return refuse(statusBadRequest, "YOU_CANNOT_LEAVE_THE_ORGANIZATION_AS_THE_ONLY_OWNER")
	}
	return nil
}

// Leave removes the caller from an organization; their OAuth grants there go with it.
func (s *Service) Leave(ctx context.Context, c Caller, organizationID string) (MemberUser, error) {
	if organizationID == "" {
		return MemberUser{}, errMemberNotFound
	}
	return runAudited(ctx, s, organizationID, c.UserID, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder) (MemberUser, error) {
		m, err := lookup.Need[MemberUser](errMemberNotFound)(memberOf(ctx, tx, c.UserID, organizationID))
		if err != nil {
			return m, err
		}
		if isCreatorRole(m.Role) {
			if err := s.assertNotLastOwner(ctx, tx, organizationID, true); err != nil {
				return m, err
			}
		}
		if err := s.drop(ctx, tx, c, m); err != nil {
			return m, err
		}
		e := memberEvent(audit.MemberLeft, m)
		e.Before = memberFields(m)
		return m, rec.Record(ctx, tx, e)
	})
}

// TransferOwnership makes the member an owner and the caller an admin, in one transaction. The two rows are locked in
// the order of member id, so two concurrent transfers cannot both succeed.
func (s *Service) TransferOwnership(ctx context.Context, organizationID, userID, role, memberID string) error {
	if role != creatorRole {
		return apierr.NewForbidden("Only an owner can transfer ownership")
	}
	_, err := runAudited(ctx, s, organizationID, userID, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder) (struct{}, error) {
		rows, err := lockTransfer(ctx, tx, organizationID, userID, memberID)
		if err != nil {
			return struct{}{}, err
		}
		parties, err := resolveTransferParties(rows, userID, memberID)
		if err != nil {
			return struct{}{}, err
		}
		if _, _, err := setMemberRole(ctx, tx, parties.target.ID, "owner"); err != nil {
			return struct{}{}, err
		}
		if _, _, err := setMemberRole(ctx, tx, parties.self.ID, "admin"); err != nil {
			return struct{}{}, err
		}
		org, err := lookup.Need[Organization](errOrgNotFound)(orgByID(ctx, tx, organizationID))
		if err != nil {
			return struct{}{}, err
		}
		return struct{}{}, rec.Record(ctx, tx, audit.Event{
			Action: audit.OrganizationOwnershipTransferred, TargetID: organizationID, TargetLabel: org.Name,
			Before: audit.OwnerFields{OwnerUserID: userID}, After: audit.OwnerFields{OwnerUserID: parties.target.UserID},
		})
	})
	return err
}
