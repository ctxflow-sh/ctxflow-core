package organizations

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/purge"
)

// Purger is the delete, restore and impact of organizations.
type Purger interface {
	DeleteOrganization(ctx context.Context, organizationID, requestedBy string) (purge.OrganizationDeleted, error)
	Restore(ctx context.Context, scope purge.Scope, t purge.Target, cancelledBy string) error
	PurgeNow(ctx context.Context, scope purge.Scope, t purge.Target, expeditedBy string) error
	ListPending(ctx context.Context, scope purge.Scope, tenantID, projectID string) ([]purge.Pending, error)
	ListPendingOrganizations(ctx context.Context, userID string) ([]purge.PendingOrganization, error)
	OrganizationDeleteImpact(ctx context.Context, organizationID string) (purge.OrganizationImpact, error)
	PendingOrganizationImpact(ctx context.Context, organizationID, userID string) (purge.OrganizationImpact, error)
	AccountDeleteImpact(ctx context.Context, userID string) (purge.AccountImpact, error)
}

// InvitationPreviewBody is what the invitation page shows of a pending invitation.
type InvitationPreviewBody struct {
	OrganizationName string `json:"organizationName"`
	InviterEmail     string `json:"inviterEmail"`
	Role             string `json:"role"`
	// Email is the email the invitation was sent to.
	Email string `json:"email"`
	// AccountExists is true when an account with that email exists: the person signs in instead of creating one.
	AccountExists bool `json:"accountExists"`
}

// OrganizationImpactBody is what deleting an organization takes with it.
type OrganizationImpactBody struct {
	purge.DeleteImpactBody
	// MembersLosingAccess counts the members by role.
	MembersLosingAccess map[string]int64 `json:"membersLosingAccess"`
	// PendingInvitations is the number of invitations the delete cancels.
	PendingInvitations *int64 `json:"pendingInvitations,omitempty"`
}

// AccountImpactBody is what deleting an account takes with it.
type AccountImpactBody struct {
	purge.DeleteImpactBody
	// AlsoDeletesOrganizations are the organizations that go with the account: the user is their only member.
	AlsoDeletesOrganizations []string `json:"alsoDeletesOrganizations"`
}

// BlockingBody is an organization that blocks the delete of an account.
type BlockingBody struct {
	ID           string `json:"id"`
	Organization string `json:"organization"`
	Members      int64  `json:"members"`
	// Others are the other members by role: who stays without an owner.
	Others map[string]int64 `json:"others"`
}

// AccountDeleteImpactBody is the answer of the account delete impact: the impact and what blocks the delete.
type AccountDeleteImpactBody struct {
	Impact    AccountImpactBody `json:"impact"`
	BlockedBy []BlockingBody    `json:"blockedBy" nullable:"false"`
}

// PendingOrganizationBody is a deleted organization that can still be restored.
type PendingOrganizationBody struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// RequestedAt is the time of the delete.
	RequestedAt string `json:"requestedAt" format:"date-time"`
	// PurgeAfter is the time at which the sweep may start.
	PurgeAfter string `json:"purgeAfter" format:"date-time"`
	// Purging is true when "delete now" was confirmed: it can no longer be restored.
	Purging bool `json:"purging"`
}

// DeleteOrganizationBody is the answer of the delete of an organization.
type DeleteOrganizationBody struct {
	purge.DeleteResultBody
	// ActiveOrganizationID is the organization the session moved to, null for none.
	ActiveOrganizationID *string `json:"activeOrganizationId" nullable:"true"`
}

// OrganizationIDBody is the body of the restore and the purge of an organization: a deleted one is never the active one.
type OrganizationIDBody struct {
	OrganizationID string `json:"organizationId" minLength:"1"`
}

// TransferBody is the body of the hand-over of ownership.
type TransferBody struct {
	MemberID string `json:"memberId" minLength:"1"`
}

type (
	previewInput struct {
		ID string `path:"id"`
	}
	previewOutput struct{ Body InvitationPreviewBody }
	accountOutput struct{ Body AccountDeleteImpactBody }
	listOutput    struct{ Body []PendingOrganizationBody }
	projectsOut   struct{ Body []purge.PendingDeletionBody }
	impactOutput  struct{ Body OrganizationImpactBody }
	pendingInput  struct {
		OrganizationID string `query:"organizationId" required:"true" minLength:"1"`
	}
	deleteOutput   struct{ Body DeleteOrganizationBody }
	idInput        struct{ Body OrganizationIDBody }
	restoreOutput  struct{ Body purge.RestoreResultBody }
	purgeOutput    struct{ Body purge.NowResultBody }
	transferInput  struct{ Body TransferBody }
	transferOutput struct {
		Body struct {
			OK bool `json:"ok" enum:"true"`
		}
	}
)

func perm(resource, action string) guard.Guard[guard.Tenant] {
	return guard.Permission(guard.Permissions{resource: {action}})
}

// internal is the declaration of an operation that is not part of the public API.
func internal(id, method, path, summary, description string, errs ...apierr.Code) api.Operation {
	return api.Operation{
		ID: id, Method: method, Path: path, Tags: []string{"Organization"}, Summary: summary, Description: description,
		Audience: api.AudienceInternal, Status: api.StatusDone, Errors: errs,
	}
}

func rolesBody(m map[string]int64) map[string]int64 {
	if m == nil {
		return map[string]int64{}
	}
	return m
}

func orgImpactBody(i purge.OrganizationImpact) OrganizationImpactBody {
	n := i.PendingInvitations
	return OrganizationImpactBody{DeleteImpactBody: purge.ToDeleteImpact(i.Impact), MembersLosingAccess: rolesBody(i.MembersLosingAccess), PendingInvitations: &n}
}

// Register declares the organization operations of /api/v1 on a.
func Register(a *api.API, svc *Service, p Purger) {
	registerPublic(a, svc)
	registerImpact(a, p)
	registerDelete(a, p)
	registerTransfer(a, svc)
}

func registerPublic(a *api.API, svc *Service) {
	api.Register(a, internal("getInvitationPreview", http.MethodGet, "/invitation-preview/{id}", "What a pending invitation says to the holder of its id",
		"Public (no session): for the page of a person who opened an invitation link. It returns the organization name, the inviter email, the role, "+
			"the invited email and whether that email already has an account. The id is the proof; every miss (bad shape, unknown, expired, answered, "+
			"cancelled, organization deleted) is the same 404.", apierr.NotFound),
		guard.None(), func(ctx context.Context, _ guard.Anonymous, in *previewInput) (*previewOutput, error) {
			row, err := svc.Preview(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			return &previewOutput{Body: InvitationPreviewBody(row)}, nil
		})
}

func registerImpact(a *api.API, p Purger) {
	api.Register(a, internal("getAccountDeleteImpact", http.MethodGet, "/account/delete-impact", "What deleting the signed-in account removes and what blocks it",
		"The organizations the user is the only member of go with the account (their counts are summed). One where they are the only owner of other members blocks it."),
		guard.Session(), func(ctx context.Context, u guard.SessionUser, _ *struct{}) (*accountOutput, error) {
			i, err := p.AccountDeleteImpact(ctx, u.UserID)
			if err != nil {
				return nil, err
			}
			blocked := make([]BlockingBody, len(i.Blocking))
			for n, b := range i.Blocking {
				blocked[n] = BlockingBody{ID: b.ID, Organization: b.Name, Members: b.Members, Others: rolesBody(b.Others)}
			}
			names := i.AlsoDeletes
			if names == nil {
				names = []string{}
			}
			return &accountOutput{Body: AccountDeleteImpactBody{
				Impact: AccountImpactBody{DeleteImpactBody: purge.ToDeleteImpact(i.Impact), AlsoDeletesOrganizations: names}, BlockedBy: blocked,
			}}, nil
		})
	api.Register(a, internal("getOrganizationDeleteImpact", http.MethodGet, "/organization/delete-impact", "What deleting the active organization removes",
		"With the members who lose access, by role. Owner only."),
		perm("organization", "delete"), func(ctx context.Context, t guard.Tenant, _ *struct{}) (*impactOutput, error) {
			i, err := p.OrganizationDeleteImpact(ctx, t.TenantID)
			if err != nil {
				return nil, err
			}
			return &impactOutput{Body: orgImpactBody(i)}, nil
		})
	api.Register(a, internal("getPendingOrganizationImpact", http.MethodGet, "/organization/pending-impact", `What "Delete now" removes for an organization pending deletion`,
		"Owner only, as the purge: counts only, with the members by role. A deleted organization is never the active one, so the id comes from the query. "+
			"403 for a member who is not an owner, 404 when it is not pending.", apierr.Forbidden, apierr.NotFound),
		guard.Session(), func(ctx context.Context, u guard.SessionUser, in *pendingInput) (*impactOutput, error) {
			i, err := p.PendingOrganizationImpact(ctx, in.OrganizationID, u.UserID)
			if err != nil {
				return nil, err
			}
			body := orgImpactBody(i)
			body.PendingInvitations = nil
			return &impactOutput{Body: body}, nil
		})
}

func registerDelete(a *api.API, p Purger) {
	api.Register(a, internal("listDeletedOrganizations", http.MethodGet, "/organization/deleted", "Deleted organizations that can still be restored",
		"The organizations of the caller, as owner, that are deleted and inside their grace period, with when each one is purged."),
		guard.Session(), func(ctx context.Context, u guard.SessionUser, _ *struct{}) (*listOutput, error) {
			rows, err := p.ListPendingOrganizations(ctx, u.UserID)
			if err != nil {
				return nil, err
			}
			out := make([]PendingOrganizationBody, len(rows))
			for i, r := range rows {
				out[i] = PendingOrganizationBody{ID: r.ID, Name: r.Name, RequestedAt: wire.ISO(r.RequestedAt), PurgeAfter: wire.ISO(r.PurgeAfter), Purging: r.Purging}
			}
			return &listOutput{Body: out}, nil
		})
	api.Register(a, internal("listDeletedProjects", http.MethodGet, "/organization/deleted-projects", "Deleted projects of the active organization that can be restored",
		"Owner and admin."),
		perm("project", "delete"), func(ctx context.Context, t guard.Tenant, _ *struct{}) (*projectsOut, error) {
			rows, err := p.ListPending(ctx, purge.ScopeProject, t.TenantID, "")
			if err != nil {
				return nil, err
			}
			return &projectsOut{Body: purge.ToPendingDeletions(rows)}, nil
		})
	api.Register(a, internal("deleteOrganization", http.MethodDelete, "/organization", "Delete the active organization",
		"Owner only. It disappears at once for every member, its service keys and personal tokens stop working (401, as a revoked key; a session of it "+
			"still gets 403), its pending invitations are cancelled and its data is purged after the grace period. Every member's session moves to their next "+
			"organization, if any.", apierr.NotFound),
		perm("organization", "delete"), func(ctx context.Context, t guard.Tenant, _ *struct{}) (*deleteOutput, error) {
			res, err := p.DeleteOrganization(ctx, t.TenantID, tenant.From(t).UserID)
			if err != nil {
				return nil, err
			}
			body := DeleteOrganizationBody{DeleteResultBody: purge.ToDeleteResult(res.MarkedDeleted)}
			if res.ActiveOrganizationID != "" {
				body.ActiveOrganizationID = &res.ActiveOrganizationID
			}
			return &deleteOutput{Body: body}, nil
		})
	api.Register(a, internal("restoreOrganization", http.MethodPost, "/organization/restore", "Undo the delete of an organization inside its grace period",
		"Owner only, as the delete. The organization comes back with its projects, environments and API keys that the delete took; the caller switches to it "+
			"with `set-active`. 403 for who is not an owner of it, 404 when it is not marked deleted, 409 once the grace period is over or its purge has started.",
		apierr.Forbidden, apierr.NotFound, apierr.Conflict),
		guard.Session(), func(ctx context.Context, u guard.SessionUser, in *idInput) (*restoreOutput, error) {
			if err := p.Restore(ctx, purge.ScopeOrganization, purge.Target{TenantID: in.Body.OrganizationID}, u.UserID); err != nil {
				return nil, err
			}
			return &restoreOutput{Body: purge.RestoreResultBody{Restored: true}}, nil
		})
	api.Register(a, internal("purgeOrganizationNow", http.MethodPost, "/organization/purge", "Delete an organization pending deletion now",
		"Owner only, as the restore: marks it and everything under it to be purged without waiting for the grace period and starts the purge. It cannot be "+
			"undone. 403 for who is not an owner of it, 404 when it is not marked deleted.", apierr.Forbidden, apierr.NotFound, apierr.Conflict),
		guard.Session(), func(ctx context.Context, u guard.SessionUser, in *idInput) (*purgeOutput, error) {
			if err := p.PurgeNow(ctx, purge.ScopeOrganization, purge.Target{TenantID: in.Body.OrganizationID}, u.UserID); err != nil {
				return nil, err
			}
			return &purgeOutput{Body: purge.NowResultBody{Purging: true}}, nil
		})
}

func registerTransfer(a *api.API, svc *Service) {
	api.Register(a, internal("transferOrganizationOwnership", http.MethodPost, "/organization/transfer-ownership", "Hand the owner role to another member",
		"Owner only. The caller becomes an admin, in one transaction. 404 when the member is not in the organization, 409 when it is already an owner.",
		apierr.NotFound, apierr.Conflict),
		perm("member", "update"), func(ctx context.Context, t guard.Tenant, in *transferInput) (*transferOutput, error) {
			if err := svc.TransferOwnership(ctx, t.TenantID, tenant.From(t).UserID, t.Role, in.Body.MemberID); err != nil {
				return nil, err
			}
			out := &transferOutput{}
			out.Body.OK = true
			return out, nil
		})
}
