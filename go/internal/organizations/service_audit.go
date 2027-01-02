package organizations

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
)

// runAudited runs a change of one organization in its transaction, which the row of the audit trail needs, and returns
// what fn returns. organizationID is not empty.
func runAudited[T any](ctx context.Context, s *Service, organizationID, userID string,
	fn func(ctx context.Context, tx db.TenantTx, rec audit.Recorder) (T, error),
) (T, error) {
	var out T
	rec, err := s.trail.For(ctx, organizationID, audit.UserActor(userID))
	if err != nil {
		return out, err
	}
	err = db.WithTenant(ctx, s.pool, organizationID, db.Options{}, func(ctx context.Context, tx db.TenantTx) (err error) {
		out, err = fn(ctx, tx, rec)
		return err
	})
	return out, err
}

// runAsMember is runAudited for a change by a member of the organization the caller names: fn also gets its id and the
// membership of the caller.
func runAsMember(ctx context.Context, s *Service, c Caller, organizationID string,
	fn func(ctx context.Context, tx db.TenantTx, rec audit.Recorder, id string, self MemberUser) (Member, error),
) (Member, error) {
	org := orgOf(c, organizationID)
	if org == "" {
		return Member{}, errNoActive
	}
	return runAudited(ctx, s, org, c.UserID, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder) (Member, error) {
		id, self, err := callerMember(ctx, tx, c, organizationID)
		if err != nil {
			return Member{}, err
		}
		return fn(ctx, tx, rec, id, self)
	})
}

func organizationFields(o Organization) audit.OrganizationFields {
	return audit.OrganizationFields{Name: &o.Name, Slug: &o.Slug}
}

// logoSecrets says that the logo changed: the trail never holds its value.
func logoSecrets(before, after *string) []audit.Secret {
	// A removed logo is stored empty: an update cannot store no logo.
	old, now := ptrx.Or(before), ptrx.Or(after)
	switch {
	case old == now:
		return nil
	case old == "":
		return []audit.Secret{audit.SecretSet("logo")}
	case now == "":
		return []audit.Secret{audit.SecretRemoved("logo")}
	}
	return []audit.Secret{audit.SecretReplaced("logo")}
}

// memberEvent is the event of a membership of a user.
func memberEvent(action audit.Action, m MemberUser) audit.Event {
	return audit.Event{Action: action, TargetID: m.ID, TargetLabel: m.UserEmail}
}

func memberFields(m MemberUser) audit.MemberFields {
	return audit.MemberFields{Email: m.UserEmail, Role: m.Role}
}

func invitationEvent(action audit.Action, i Invitation) audit.Event {
	return audit.Event{Action: action, TargetID: i.ID, TargetLabel: i.Email}
}

func invitationFields(i Invitation) audit.MemberFields {
	return audit.MemberFields{Email: i.Email, Role: ptrx.Or(i.Role)}
}
