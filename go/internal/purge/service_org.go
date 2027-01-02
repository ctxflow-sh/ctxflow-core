package purge

import (
	"context"
	"errors"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// PendingOrganization is an organization in its grace period, as listed to its owners.
type PendingOrganization struct {
	ID          string
	Name        string
	RequestedAt time.Time
	PurgeAfter  time.Time
	// Purging is true when "delete now" was confirmed: it can no longer be restored.
	Purging bool
}

// OrganizationDeleted is the result of the delete of an organization.
type OrganizationDeleted struct {
	MarkedDeleted
	// ActiveOrganizationID is the organization the requester's sessions moved to; empty for none.
	ActiveOrganizationID string
}

// DeleteOrganization marks the organization deleted, cancels its pending invitations and moves every session that had
// it active to the next live organization of its user, or to none. 404 when it is missing or already marked. Members
// keep their rows until the purge, so a restore can undo it, but lose access at once.
func (s *Service) DeleteOrganization(ctx context.Context, organizationID, requestedBy string) (out OrganizationDeleted, err error) {
	rec, err := s.trail.For(ctx, organizationID, audit.ActorFromRef(requestedBy))
	if err != nil {
		return out, err
	}
	err = db.WithTenant(ctx, s.pool, organizationID, db.Options{}, func(ctx context.Context, tx db.TenantTx) error {
		out, err = deleteOrganizationIn(ctx, tx, rec, organizationID, requestedBy)
		return err
	})
	return out, err
}

func deleteOrganizationIn(ctx context.Context, tx db.TenantTx, rec audit.Recorder, organizationID, requestedBy string) (OrganizationDeleted, error) {
	t := Target{TenantID: organizationID}
	name, err := targetName(ctx, tx, ScopeOrganization, t)
	if err != nil {
		return OrganizationDeleted{}, err
	}
	marked, found, err := readMark(ctx, tx, ScopeOrganization, t, requestedBy)
	if err != nil {
		return OrganizationDeleted{}, err
	}
	if !found {
		return OrganizationDeleted{}, notFound(ScopeOrganization)
	}
	next, err := moveOrganizationSessions(ctx, tx, organizationID, requestedBy)
	if err != nil {
		return OrganizationDeleted{}, err
	}
	if err := rec.Record(ctx, tx, eventOf(deleted, ScopeOrganization, t, name)); err != nil {
		return OrganizationDeleted{}, err
	}
	return OrganizationDeleted{MarkedDeleted: marked, ActiveOrganizationID: next}, nil
}

// OrganizationImpact is what deleting an organization takes with it.
type OrganizationImpact struct {
	Impact
	// MembersLosingAccess counts the members by role.
	MembersLosingAccess map[string]int64
	// PendingInvitations is the number of invitations the delete cancels.
	PendingInvitations int64
}

// OrganizationDeleteImpact is what deleting the live organization takes, in one snapshot.
func (s *Service) OrganizationDeleteImpact(ctx context.Context, organizationID string) (out OrganizationImpact, err error) {
	err = db.WithTenant(ctx, s.pool, organizationID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
		if out.Impact, err = organizationImpact(ctx, tx, organizationID); err != nil {
			return err
		}
		if out.MembersLosingAccess, err = membersByRole(ctx, tx, organizationID); err != nil {
			return err
		}
		out.PendingInvitations, err = pendingInvitations(ctx, tx, organizationID)
		return err
	})
	return out, err
}

// PendingOrganizationImpact is what "delete now" takes with an organization pending deletion, with its members by
// role. 404 when it is not pending, 403 unless userID is an owner (the database checks).
func (s *Service) PendingOrganizationImpact(ctx context.Context, organizationID, userID string) (out OrganizationImpact, err error) {
	err = db.WithTenant(ctx, s.pool, organizationID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
		if out.Impact, err = readPendingImpact(ctx, tx, ScopeOrganization, Target{TenantID: organizationID}, userID); err != nil {
			return err
		}
		out.MembersLosingAccess, err = membersByRole(ctx, tx, organizationID)
		return err
	})
	return out, err
}

// ListPendingOrganizations lists the organizations of a user, as owner, in their grace period.
func (s *Service) ListPendingOrganizations(ctx context.Context, userID string) (out []PendingOrganization, err error) {
	err = db.WithoutTenant(ctx, s.pool, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) error {
		out, err = readPendingOrganizations(ctx, tx, userID)
		return err
	})
	return out, err
}

// AccountOrganizations sorts the organizations of a user into those that go with their account and those that block
// its delete.
func (s *Service) AccountOrganizations(ctx context.Context, userID string) (out AccountOrganizations, err error) {
	err = db.WithoutTenant(ctx, s.pool, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) error {
		out, err = readAccountOrganizations(ctx, tx, userID)
		return err
	})
	return out, err
}

// PrepareAccountDelete is the sole-owner check and the delete of the organizations the user is alone in, before the
// user row goes. One transaction: the organizations of the user are locked (in the order member_keep_owner uses), the
// rule is checked again under the lock, and either every organization the user is alone in is marked or none.
func (s *Service) PrepareAccountDelete(ctx context.Context, userID string) error {
	recorders, err := s.accountRecorders(ctx, userID)
	if err != nil {
		return err
	}
	err = db.WithTenantSwitch(ctx, s.pool, func(ctx context.Context, tx db.TenantTx, enter func(context.Context, string) error) error {
		if err := readLockOrganizations(ctx, tx, userID); err != nil {
			return err
		}
		found, err := readAccountOrganizations(ctx, tx, userID)
		if err != nil {
			return err
		}
		if err := AssertAccountDeletable(found); err != nil {
			return err
		}
		return deleteAlone(ctx, tx, enter, recorders, found, userID)
	})
	return lastOwnerRefusal(err)
}

// deleteAlone marks deleted the organizations the user is alone in, in the transaction of the account delete.
func deleteAlone(ctx context.Context, tx db.TenantTx, enter func(context.Context, string) error,
	recorders map[string]audit.Recorder, found AccountOrganizations, userID string,
) error {
	for _, org := range found.Alone {
		if err := enter(ctx, org.ID); err != nil {
			return err
		}
		rec, ok := recorders[org.ID]
		if !ok {
			return errAccountChanged
		}
		if _, err := deleteOrganizationIn(ctx, tx, rec, org.ID, userID); err != nil {
			return err
		}
	}
	return nil
}

// errAccountChanged means the organizations of the user changed between the reads of an account delete.
var errAccountChanged = errors.New("purge: the organizations of the account changed, try again")

// accountRecorders is the recorder of each organization that goes with the account. It is read before the transaction of
// the delete: the entitlements are read on another connection.
func (s *Service) accountRecorders(ctx context.Context, userID string) (map[string]audit.Recorder, error) {
	found, err := s.AccountOrganizations(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]audit.Recorder, len(found.Alone))
	for _, org := range found.Alone {
		if out[org.ID], err = s.trail.For(ctx, org.ID, audit.UserActor(userID)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// AccountImpact is what deleting an account takes with it and what blocks it.
type AccountImpact struct {
	// Impact is the sum of the impacts of the organizations that go with the account.
	Impact Impact
	// AlsoDeletes are the names of those organizations.
	AlsoDeletes []string
	Blocking    []BlockingOrganization
}

// AccountDeleteImpact is what deleting the account of a user takes with it: the organizations the user is alone in, one
// snapshot each, and the organizations that block it.
func (s *Service) AccountDeleteImpact(ctx context.Context, userID string) (AccountImpact, error) {
	found, err := s.AccountOrganizations(ctx, userID)
	if err != nil {
		return AccountImpact{}, err
	}
	total := Impact{Projects: new(int64), Environments: new(int64)}
	names := make([]string, len(found.Alone))
	for i, org := range found.Alone {
		names[i] = org.Name
		one, err := s.OrganizationDeleteImpact(ctx, org.ID)
		if err != nil {
			return AccountImpact{}, err
		}
		addImpact(&total, one.Impact)
	}
	return AccountImpact{Impact: total, AlsoDeletes: names, Blocking: found.Blocking}, nil
}

// addImpact adds one organization's impact to the total of an account.
func addImpact(total *Impact, one Impact) {
	if one.Projects != nil {
		*total.Projects += *one.Projects
	}
	if one.Environments != nil {
		*total.Environments += *one.Environments
	}
	total.Spans += one.Spans
	total.ActiveAPIKeys += one.ActiveAPIKeys
	if one.LastIngestAt != nil && (total.LastIngestAt == nil || one.LastIngestAt.After(*total.LastIngestAt)) {
		total.LastIngestAt = one.LastIngestAt
	}
}
