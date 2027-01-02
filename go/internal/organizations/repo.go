package organizations

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// MemberUser is a member with the public fields of its user.
type MemberUser GetMemberRow

// lastOwner turns the refusal of the database to leave an organization without an owner into the 409 of the rule.
func lastOwner(err error) error {
	if db.LastOwnerViolation(err) {
		return errLastOwner
	}
	return err
}

func orgByID(ctx context.Context, tx db.Handle, id string) (Organization, bool, error) {
	o, err := New(db.Q(tx)).GetOrganization(ctx, id)
	return lookup.Found(o, err, "get organization")
}

// holdOrg is orgByID with the row locked until the transaction ends, so that what a change starts from stays true.
func holdOrg(ctx context.Context, tx db.Handle, id string) (Organization, bool, error) {
	if err := New(db.Q(tx)).LockOrganization(ctx, id); err != nil {
		return Organization{}, false, db.Wrap(err, "lock organization")
	}
	return orgByID(ctx, tx, id)
}

func orgBySlug(ctx context.Context, tx db.Handle, slug string) (Organization, bool, error) {
	o, err := New(db.Q(tx)).GetOrganizationBySlug(ctx, slug)
	return lookup.Found(o, err, "get organization by slug")
}

func addOrg(ctx context.Context, tx db.Handle, o InsertOrganizationParams) (Organization, error) {
	row, err := New(db.Q(tx)).InsertOrganization(ctx, o)
	return row, db.Wrap(err, "insert organization")
}

func updateOrg(ctx context.Context, tx db.Handle, p UpdateOrganizationParams) (Organization, error) {
	row, err := New(db.Q(tx)).UpdateOrganization(ctx, p)
	return row, db.Wrap(err, "update organization")
}

func countOrgsOf(ctx context.Context, tx db.Handle, userID string) (int64, error) {
	n, err := New(db.Q(tx)).CountOrganizationsOf(ctx, userID)
	return n, db.Wrap(err, "count organizations")
}

func liveOrgsOf(ctx context.Context, tx db.Handle, userID string) ([]Organization, error) {
	rows, err := New(db.Q(tx)).ListLiveOrganizationsOf(ctx, userID)
	return rows, db.Wrap(err, "list organizations")
}

// deletedAmong returns the ids of the organizations that are marked deleted.
func deletedAmong(ctx context.Context, tx db.Handle, ids []string) ([]string, error) {
	rows, err := New(db.Q(tx)).DeletedOrganizationIDs(ctx, ids)
	return rows, db.Wrap(err, "deleted organizations")
}

func idsBySlug(ctx context.Context, tx db.Handle, slugs []string) ([]string, error) {
	rows, err := New(db.Q(tx)).OrganizationIDsBySlug(ctx, slugs)
	return rows, db.Wrap(err, "organizations by slug")
}

func memberOf(ctx context.Context, tx db.Handle, userID, organizationID string) (MemberUser, bool, error) {
	m, err := New(db.Q(tx)).GetMember(ctx, GetMemberParams{UserID: userID, OrganizationID: organizationID})
	v, ok, err := lookup.Found(m, err, "get member")
	return MemberUser(v), ok, err
}

func memberByID(ctx context.Context, tx db.Handle, id string) (MemberUser, bool, error) {
	m, err := New(db.Q(tx)).GetMemberByID(ctx, id)
	v, ok, err := lookup.Found(m, err, "get member by id")
	return MemberUser(v), ok, err
}

func memberByEmail(ctx context.Context, tx db.Handle, organizationID, email string) (MemberUser, bool, error) {
	m, err := New(db.Q(tx)).GetMemberByEmail(ctx, GetMemberByEmailParams{OrganizationID: organizationID, Email: email})
	v, ok, err := lookup.Found(m, err, "get member by email")
	return MemberUser(v), ok, err
}

// allMembers is the page limit that lists every member of an organization.
const allMembers int32 = math.MaxInt32

func listMembersOf(ctx context.Context, tx db.Handle, organizationID string, limit, offset int32) ([]MemberUser, error) {
	rows, err := New(db.Q(tx)).ListMembers(ctx, ListMembersParams{OrganizationID: organizationID, PageLimit: limit, PageOffset: offset})
	if err != nil {
		return nil, fmt.Errorf("list members: %w", err)
	}
	return slicesx.Map(rows, func(r ListMembersRow) MemberUser { return MemberUser(r) }), nil
}

func countMembersOf(ctx context.Context, tx db.Handle, organizationID string) (int64, error) {
	n, err := New(db.Q(tx)).CountMembers(ctx, organizationID)
	return n, db.Wrap(err, "count members")
}

func addMember(ctx context.Context, tx db.Handle, p InsertMemberParams) (Member, error) {
	m, err := New(db.Q(tx)).InsertMember(ctx, p)
	return m, db.Wrap(lastOwner(err), "insert member")
}

func setMemberRole(ctx context.Context, tx db.Handle, id, role string) (Member, bool, error) {
	m, err := New(db.Q(tx)).UpdateMemberRole(ctx, UpdateMemberRoleParams{ID: id, Role: role})
	return lookup.Found(m, lastOwner(err), "update member role")
}

func deleteMemberRow(ctx context.Context, tx db.Handle, id string) error {
	return db.Wrap(lastOwner(New(db.Q(tx)).DeleteMember(ctx, id)), "delete member")
}

// lockTransfer locks the rows of the caller and of the target, in the order of member id.
func lockTransfer(ctx context.Context, tx db.Handle, organizationID, userID, memberID string) ([]memberRow, error) {
	rows, err := New(db.Q(tx)).LockTransferMembers(ctx, LockTransferMembersParams{OrganizationID: organizationID, UserID: userID, MemberID: memberID})
	if err != nil {
		return nil, fmt.Errorf("lock members: %w", err)
	}
	return slicesx.Map(rows, func(r LockTransferMembersRow) memberRow { return memberRow(r) }), nil
}

func invitationByID(ctx context.Context, tx db.Handle, id string) (Invitation, bool, error) {
	i, err := New(db.Q(tx)).GetInvitation(ctx, id)
	return lookup.Found(i, err, "get invitation")
}

// livePending lists the pending invitations of an organization that did not expire; email narrows it when not empty.
func livePending(ctx context.Context, tx db.Handle, organizationID, email string) ([]Invitation, error) {
	var e *string
	if email != "" {
		e = &email
	}
	rows, err := New(db.Q(tx)).ListLivePendingInvitations(ctx, ListLivePendingInvitationsParams{OrganizationID: organizationID, Email: e})
	return rows, db.Wrap(err, "list pending invitations")
}

func addInvitation(ctx context.Context, tx db.Handle, p InsertInvitationParams) (Invitation, error) {
	i, err := New(db.Q(tx)).InsertInvitation(ctx, p)
	return i, db.Wrap(err, "insert invitation")
}

// movePending sets the status of a pending invitation; gone when it is not pending, so of two concurrent changes one
// wins.
func movePending(ctx context.Context, tx db.Handle, id, status string, gone error) (Invitation, error) {
	i, err := New(db.Q(tx)).SetPendingInvitationStatus(ctx, SetPendingInvitationStatusParams{ID: id, Status: status})
	return lookup.Need[Invitation](gone)(lookup.Found(i, err, "set invitation status"))
}

func prolongInvitation(ctx context.Context, tx db.Handle, id string, expiresAt time.Time) error {
	return db.Wrap(New(db.Q(tx)).ExtendInvitation(ctx, ExtendInvitationParams{ID: id, ExpiresAt: expiresAt}), "extend invitation")
}

func invitationsOf(ctx context.Context, tx db.Handle, organizationID string) ([]Invitation, error) {
	rows, err := New(db.Q(tx)).ListInvitations(ctx, organizationID)
	return rows, db.Wrap(err, "list invitations")
}

func invitationsTo(ctx context.Context, tx db.Handle, email string) ([]ListUserInvitationsRow, error) {
	rows, err := New(db.Q(tx)).ListUserInvitations(ctx, email)
	return rows, db.Wrap(err, "list user invitations")
}

func invitationPreview(ctx context.Context, tx db.Handle, id string) (GetInvitationPreviewRow, bool, error) {
	r, err := New(db.Q(tx)).GetInvitationPreview(ctx, id)
	return lookup.Found(r, err, "invitation preview")
}

func inviterEmail(ctx context.Context, tx db.Handle, userID, organizationID string) (string, bool, error) {
	e, err := New(db.Q(tx)).GetInviterEmail(ctx, GetInviterEmailParams{UserID: userID, OrganizationID: organizationID})
	return lookup.Found(e, err, "inviter email")
}

// setActive sets the active organization of a session; an empty id clears it.
func setActive(ctx context.Context, tx db.Handle, sessionID, organizationID string) error {
	var o *string
	if organizationID != "" {
		o = &organizationID
	}
	return db.Wrap(New(db.Q(tx)).SetSessionActiveOrganization(ctx, SetSessionActiveOrganizationParams{SessionID: sessionID, OrganizationID: o}), "set active organization")
}

func findUserByEmail(ctx context.Context, tx db.Handle, email string) (string, bool, error) {
	id, err := New(db.Q(tx)).UserIDByEmail(ctx, email)
	return lookup.Found(id, err, "user by email")
}

// revokeGrants deletes the OAuth grants of a user bound to an organization: joining again needs a new approval.
func revokeGrants(ctx context.Context, tx db.Handle, userID, organizationID string) error {
	q := New(db.Q(tx))
	if err := q.DeleteConsentsOf(ctx, DeleteConsentsOfParams{UserID: &userID, OrganizationID: &organizationID}); err != nil {
		return fmt.Errorf("delete consents: %w", err)
	}
	if err := q.DeleteRefreshTokensOf(ctx, DeleteRefreshTokensOfParams{UserID: userID, OrganizationID: &organizationID}); err != nil {
		return fmt.Errorf("delete refresh tokens: %w", err)
	}
	if err := q.DeleteAccessTokensOf(ctx, DeleteAccessTokensOfParams{UserID: &userID, OrganizationID: &organizationID}); err != nil {
		return fmt.Errorf("delete access tokens: %w", err)
	}
	return nil
}
