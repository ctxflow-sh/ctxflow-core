package purge

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// moveOrganizationSessions is the side effects of the delete of an organization, inside its transaction: the pending
// invitations are cancelled and every session that had it active moves on. It returns the organization the user
// starts in now, empty for none.
func moveOrganizationSessions(ctx context.Context, tx db.TenantTx, organizationID, userID string) (string, error) {
	q := New(db.Q(tx))
	if err := q.CancelPendingInvitations(ctx, organizationID); err != nil {
		return "", fmt.Errorf("cancel invitations: %w", err)
	}
	if err := q.MoveActiveSessions(ctx, &organizationID); err != nil {
		return "", fmt.Errorf("move sessions: %w", err)
	}
	next, err := q.OldestLiveOrganization(ctx, userID)
	if errors.Is(err, db.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("oldest live organization: %w", err)
	}
	return next, nil
}

// readPendingOrganizations lists the organizations of a user, as owner, in their grace period.
func readPendingOrganizations(ctx context.Context, tx db.Unscoped, userID string) ([]PendingOrganization, error) {
	rows, err := New(db.Q(tx)).ListPendingOrganizations(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list pending organizations: %w", err)
	}
	out := make([]PendingOrganization, len(rows))
	for i, r := range rows {
		out[i] = PendingOrganization{ID: r.ID, Name: r.Name, RequestedAt: r.RequestedAt.Time, PurgeAfter: GraceEnd(r.RequestedAt.Time), Purging: r.Purging}
	}
	return out, nil
}

// readLockOrganizations locks the organizations of a user by id.
func readLockOrganizations(ctx context.Context, tx db.TenantTx, userID string) error {
	if err := New(db.Q(tx)).LockOrganizationsOf(ctx, userID); err != nil {
		return fmt.Errorf("lock organizations: %w", err)
	}
	return nil
}

// readAccountOrganizations sorts the live organizations of a user into those that go with the account and those that block
// it.
func readAccountOrganizations(ctx context.Context, tx db.Handle, userID string) (AccountOrganizations, error) {
	q := New(db.Q(tx))
	rows, err := q.AccountOrganizations(ctx, userID)
	if err != nil {
		return AccountOrganizations{}, fmt.Errorf("account organizations: %w", err)
	}
	out := AccountOrganizations{Alone: []OrganizationRef{}, Blocking: []BlockingOrganization{}}
	for _, r := range rows {
		switch {
		case r.Members == 1:
			out.Alone = append(out.Alone, OrganizationRef{ID: r.ID, Name: r.Name})
		case r.IsOwner && r.Owners == 1:
			roles, err := q.MemberRoles(ctx, MemberRolesParams{OrganizationID: r.ID, ExceptUserID: userID})
			if err != nil {
				return AccountOrganizations{}, fmt.Errorf("member roles: %w", err)
			}
			out.Blocking = append(out.Blocking, BlockingOrganization{OrganizationRef: OrganizationRef{ID: r.ID, Name: r.Name}, Members: r.Members, Others: CountByRole(roles)})
		}
	}
	return out, nil
}

// membersByRole counts the members of an organization by role.
func membersByRole(ctx context.Context, tx db.Handle, organizationID string) (map[string]int64, error) {
	roles, err := New(db.Q(tx)).MemberRoles(ctx, MemberRolesParams{OrganizationID: organizationID})
	if err != nil {
		return nil, fmt.Errorf("member roles: %w", err)
	}
	return CountByRole(roles), nil
}

// pendingInvitations counts the pending invitations of an organization: its delete cancels them.
func pendingInvitations(ctx context.Context, tx db.Handle, organizationID string) (int64, error) {
	n, err := New(db.Q(tx)).PendingInvitationCount(ctx, organizationID)
	if err != nil {
		return 0, fmt.Errorf("count pending invitations: %w", err)
	}
	return n, nil
}

// organizationImpact counts what deleting the organization removes, one live project at a time: the ledger tables are
// isolated by project.
func organizationImpact(ctx context.Context, tx db.TenantTx, tenantID string) (Impact, error) {
	q := New(db.Q(tx))
	ids, err := q.LiveProjectIDs(ctx, tenantID)
	if err != nil {
		return Impact{}, fmt.Errorf("live projects: %w", err)
	}
	var total struct {
		envs, spans, keys int64
		last              *time.Time
	}
	for _, id := range ids {
		if err := tx.InProject(ctx, id); err != nil {
			return Impact{}, err
		}
		row, err := q.CountCovered(ctx, CountCoveredParams{TenantID: tenantID, ProjectID: &id})
		if err != nil {
			return Impact{}, fmt.Errorf("count covered: %w", err)
		}
		total.envs += row.Environments
		total.spans += row.Spans
		total.keys += row.Keys
		if row.LastIngest.Valid && (total.last == nil || row.LastIngest.Time.After(*total.last)) {
			t := row.LastIngest.Time
			total.last = &t
		}
	}
	projects := int64(len(ids))
	return Impact{Projects: &projects, Environments: &total.envs, Spans: total.spans, ActiveAPIKeys: total.keys, LastIngestAt: total.last}, nil
}

// lastOwnerRefusal turns the refusal of the database to leave an organization without an owner into the 409 of the
// rule; any other error stays as it is.
func lastOwnerRefusal(err error) error {
	if db.LastOwnerViolation(err) {
		return lastOwnerError()
	}
	return err
}
