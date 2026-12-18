package organizations

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// MemberUser is a member with the public fields of its user.
type MemberUser GetMemberRow

// found turns "no row" into false, so a caller tells a miss from a failure.
func found[T any](v T, err error, what string) (T, bool, error) {
	if errors.Is(err, db.ErrNoRows) {
		var zero T
		return zero, false, nil
	}
	if err != nil {
		var zero T
		return zero, false, fmt.Errorf("%s: %w", what, err)
	}
	return v, true, nil
}

// lastOwner turns the refusal of the database to leave an organization without an owner into the 409 of the rule.
func lastOwner(err error) error {
	if db.LastOwnerViolation(err) {
		return errLastOwner
	}
	return err
}

// need turns a lookup into its value, or into the refusal miss when it found nothing.
func need[T any](miss error) func(T, bool, error) (T, error) {
	return func(v T, ok bool, err error) (T, error) {
		if err == nil && !ok {
			err = miss
		}
		return v, err
	}
}

func wrap(err error, what string) error {
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

func orgByID(ctx context.Context, tx db.Handle, id string) (Organization, bool, error) {
	o, err := New(db.Q(tx)).GetOrganization(ctx, id)
	return found(o, err, "get organization")
}

func orgBySlug(ctx context.Context, tx db.Handle, slug string) (Organization, bool, error) {
	o, err := New(db.Q(tx)).GetOrganizationBySlug(ctx, slug)
	return found(o, err, "get organization by slug")
}

func addOrg(ctx context.Context, tx db.Handle, o InsertOrganizationParams) (Organization, error) {
	row, err := New(db.Q(tx)).InsertOrganization(ctx, o)
	return row, wrap(err, "insert organization")
}

func updateOrg(ctx context.Context, tx db.Handle, p UpdateOrganizationParams) (Organization, error) {
	row, err := New(db.Q(tx)).UpdateOrganization(ctx, p)
	return row, wrap(err, "update organization")
}

func countOrgsOf(ctx context.Context, tx db.Handle, userID string) (int64, error) {
	n, err := New(db.Q(tx)).CountOrganizationsOf(ctx, userID)
	return n, wrap(err, "count organizations")
}

func liveOrgsOf(ctx context.Context, tx db.Handle, userID string) ([]Organization, error) {
	rows, err := New(db.Q(tx)).ListLiveOrganizationsOf(ctx, userID)
	return rows, wrap(err, "list organizations")
}

// deletedAmong returns the ids of the organizations that are marked deleted.
func deletedAmong(ctx context.Context, tx db.Handle, ids []string) ([]string, error) {
	rows, err := New(db.Q(tx)).DeletedOrganizationIDs(ctx, ids)
	return rows, wrap(err, "deleted organizations")
}

func idsBySlug(ctx context.Context, tx db.Handle, slugs []string) ([]string, error) {
	rows, err := New(db.Q(tx)).OrganizationIDsBySlug(ctx, slugs)
	return rows, wrap(err, "organizations by slug")
}

func memberOf(ctx context.Context, tx db.Handle, userID, organizationID string) (MemberUser, bool, error) {
	m, err := New(db.Q(tx)).GetMember(ctx, GetMemberParams{UserID: userID, OrganizationID: organizationID})
	v, ok, err := found(m, err, "get member")
	return MemberUser(v), ok, err
}

func memberByID(ctx context.Context, tx db.Handle, id string) (MemberUser, bool, error) {
	m, err := New(db.Q(tx)).GetMemberByID(ctx, id)
	v, ok, err := found(m, err, "get member by id")
	return MemberUser(v), ok, err
}

func memberByEmail(ctx context.Context, tx db.Handle, organizationID, email string) (MemberUser, bool, error) {
	m, err := New(db.Q(tx)).GetMemberByEmail(ctx, GetMemberByEmailParams{OrganizationID: organizationID, Email: email})
	v, ok, err := found(m, err, "get member by email")
	return MemberUser(v), ok, err
}

func listMembersOf(ctx context.Context, tx db.Handle, organizationID string, limit, offset int32) ([]MemberUser, error) {
	rows, err := New(db.Q(tx)).ListMembers(ctx, ListMembersParams{OrganizationID: organizationID, PageLimit: limit, PageOffset: offset})
	if err != nil {
		return nil, fmt.Errorf("list members: %w", err)
	}
	out := make([]MemberUser, len(rows))
	for i, r := range rows {
		out[i] = MemberUser(r)
	}
	return out, nil
}

func countMembersOf(ctx context.Context, tx db.Handle, organizationID string) (int64, error) {
	n, err := New(db.Q(tx)).CountMembers(ctx, organizationID)
	return n, wrap(err, "count members")
}

func addMember(ctx context.Context, tx db.Handle, p InsertMemberParams) (Member, error) {
	m, err := New(db.Q(tx)).InsertMember(ctx, p)
	return m, wrap(lastOwner(err), "insert member")
}

func setMemberRole(ctx context.Context, tx db.Handle, id, role string) (Member, bool, error) {
	m, err := New(db.Q(tx)).UpdateMemberRole(ctx, UpdateMemberRoleParams{ID: id, Role: role})
	return found(m, lastOwner(err), "update member role")
}

func deleteMemberRow(ctx context.Context, tx db.Handle, id string) error {
	return wrap(lastOwner(New(db.Q(tx)).DeleteMember(ctx, id)), "delete member")
}

// lockTransfer locks the rows of the caller and of the target, in the order of member id.
func lockTransfer(ctx context.Context, tx db.Handle, organizationID, userID, memberID string) ([]memberRow, error) {
	rows, err := New(db.Q(tx)).LockTransferMembers(ctx, LockTransferMembersParams{OrganizationID: organizationID, UserID: userID, MemberID: memberID})
	if err != nil {
		return nil, fmt.Errorf("lock members: %w", err)
	}
	out := make([]memberRow, len(rows))
	for i, r := range rows {
		out[i] = memberRow(r)
	}
	return out, nil
}

func invitationByID(ctx context.Context, tx db.Handle, id string) (Invitation, bool, error) {
	i, err := New(db.Q(tx)).GetInvitation(ctx, id)
	return found(i, err, "get invitation")
}

// livePending lists the pending invitations of an organization that did not expire; email narrows it when not empty.
func livePending(ctx context.Context, tx db.Handle, organizationID, email string) ([]Invitation, error) {
	var e *string
	if email != "" {
		e = &email
	}
	rows, err := New(db.Q(tx)).ListLivePendingInvitations(ctx, ListLivePendingInvitationsParams{OrganizationID: organizationID, Email: e})
	return rows, wrap(err, "list pending invitations")
}

func addInvitation(ctx context.Context, tx db.Handle, p InsertInvitationParams) (Invitation, error) {
	i, err := New(db.Q(tx)).InsertInvitation(ctx, p)
	return i, wrap(err, "insert invitation")
}

// moveInvitation sets the status; from, when not empty, is the status the invitation must have. False when no row changed.
func moveInvitation(ctx context.Context, tx db.Handle, id, status, from string) (Invitation, bool, error) {
	var f *string
	if from != "" {
		f = &from
	}
	i, err := New(db.Q(tx)).SetInvitationStatus(ctx, SetInvitationStatusParams{ID: id, Status: status, FromStatus: f})
	return found(i, err, "set invitation status")
}

func prolongInvitation(ctx context.Context, tx db.Handle, id string, expiresAt time.Time) error {
	return wrap(New(db.Q(tx)).ExtendInvitation(ctx, ExtendInvitationParams{ID: id, ExpiresAt: expiresAt}), "extend invitation")
}

func invitationsOf(ctx context.Context, tx db.Handle, organizationID string) ([]Invitation, error) {
	rows, err := New(db.Q(tx)).ListInvitations(ctx, organizationID)
	return rows, wrap(err, "list invitations")
}

func invitationsTo(ctx context.Context, tx db.Handle, email string) ([]ListUserInvitationsRow, error) {
	rows, err := New(db.Q(tx)).ListUserInvitations(ctx, email)
	return rows, wrap(err, "list user invitations")
}

func invitationPreview(ctx context.Context, tx db.Handle, id string) (GetInvitationPreviewRow, bool, error) {
	r, err := New(db.Q(tx)).GetInvitationPreview(ctx, id)
	return found(r, err, "invitation preview")
}

func inviterEmail(ctx context.Context, tx db.Handle, userID, organizationID string) (string, bool, error) {
	e, err := New(db.Q(tx)).GetInviterEmail(ctx, GetInviterEmailParams{UserID: userID, OrganizationID: organizationID})
	return found(e, err, "inviter email")
}

// setActive sets the active organization of a session; an empty id clears it.
func setActive(ctx context.Context, tx db.Handle, sessionID, organizationID string) error {
	var o *string
	if organizationID != "" {
		o = &organizationID
	}
	return wrap(New(db.Q(tx)).SetSessionActiveOrganization(ctx, SetSessionActiveOrganizationParams{SessionID: sessionID, OrganizationID: o}), "set active organization")
}

func findUserByEmail(ctx context.Context, tx db.Handle, email string) (string, bool, error) {
	id, err := New(db.Q(tx)).UserIDByEmail(ctx, email)
	return found(id, err, "user by email")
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
