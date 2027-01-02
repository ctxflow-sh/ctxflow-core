package organizations

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// Entitler gives the entitlements (the limits) of a tenant.
type Entitler interface {
	Entitlements(ctx context.Context, tenantID string) (license.Entitlements, error)
}

// Mailer sends the invitation mail.
type Mailer interface {
	Configured() bool
	Send(ctx context.Context, msg mail.Message) error
}

// Service holds the use cases of organizations, members and invitations.
type Service struct {
	pool    *db.Pool
	ent     Entitler
	mailer  Mailer
	baseURL string
	trail   audit.Source
	log     *slog.Logger
	now     func() time.Time
}

// NewService returns a Service. baseURL is the public URL of the app: the invitation mail links to it.
func NewService(pool *db.Pool, ent Entitler, mailer Mailer, baseURL string, trail audit.Source, log *slog.Logger) *Service {
	return &Service{pool: pool, ent: ent, mailer: mailer, baseURL: baseURL, trail: trail, log: log, now: time.Now}
}

// Caller is the user and the session that make a request.
type Caller struct {
	UserID               string
	Email                string
	EmailVerified        bool
	SessionID            string
	ActiveOrganizationID string
}

// run runs fn in one transaction with no tenant (the tables of this module have no row-level security) and returns
// what it returns.
func run[T any](ctx context.Context, s *Service, mode txmode.Mode, fn func(ctx context.Context, tx db.Unscoped) (T, error)) (T, error) {
	var out T
	err := db.WithoutTenant(ctx, s.pool, mode, func(ctx context.Context, tx db.Unscoped) (err error) {
		out, err = fn(ctx, tx)
		return err
	})
	return out, err
}

// runRefusable is run for a use case whose refusal must commit the change it made (the active organization of a user who
// is not a member is cleared): the refusal comes back as the error after the commit.
func runRefusable[T any](ctx context.Context, s *Service, fn func(ctx context.Context, tx db.Unscoped) (value T, refusal, err error)) (T, error) {
	var refusal error
	out, err := run(ctx, s, txmode.ReadWrite, func(ctx context.Context, tx db.Unscoped) (value T, err error) {
		value, refusal, err = fn(ctx, tx)
		return value, err
	})
	if err == nil {
		err = refusal
	}
	return out, err
}

// orgOf is the organization a request names, else the active one of the session.
func orgOf(c Caller, id string) string {
	if id != "" {
		return id
	}
	return c.ActiveOrganizationID
}

// orgRefID resolves an organization named by id or by slug; the active one of the caller when neither is given.
func orgRefID(ctx context.Context, tx db.Handle, c Caller, ref OrgRef) (string, error) {
	if ref.Slug == "" {
		return orgOf(c, ref.ID), nil
	}
	o, err := lookup.Need[Organization](errOrgNotFound)(orgBySlug(ctx, tx, ref.Slug))
	return o.ID, err
}

// AssertLive is a 403 when any organization the request names (by id or slug), or else the active organization of its
// session, is marked deleted: an organization pending deletion answers no organization endpoint.
func (s *Service) AssertLive(ctx context.Context, ids, slugs []string, active string) error {
	_, err := run(ctx, s, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) (struct{}, error) {
		all := append([]string(nil), ids...)
		if len(slugs) > 0 {
			bySlug, err := idsBySlug(ctx, tx, slugs)
			if err != nil {
				return struct{}{}, err
			}
			all = append(all, bySlug...)
		}
		if len(all) == 0 && active != "" {
			all = append(all, active)
		}
		if len(all) == 0 {
			return struct{}{}, nil
		}
		deleted, err := deletedAmong(ctx, tx, all)
		if err == nil && len(deleted) > 0 {
			err = errOrgDeleted
		}
		return struct{}{}, err
	})
	return err
}

// MemberChange is a request to change the members of an organization.
type MemberChange struct {
	Path           string
	OrganizationID string
	// Target is a member id or an email; empty for none.
	Target string
	Roles  []string
}

// AssertMemberChange runs the last-owner and admin-owner rules before the endpoint does its own checks.
func (s *Service) AssertMemberChange(ctx context.Context, c Caller, ch MemberChange) error {
	_, err := run(ctx, s, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) (struct{}, error) {
		list, err := listMembersOf(ctx, tx, ch.OrganizationID, allMembers, 0)
		if err != nil {
			return struct{}{}, err
		}
		members := slicesx.Map(list, func(m MemberUser) memberRow { return memberRow{ID: m.ID, UserID: m.UserID, Role: m.Role} })
		target, err := findTarget(ctx, tx, members, ch.Target)
		if err != nil {
			return struct{}{}, err
		}
		if f := checkMemberChange(memberChange{path: ch.Path, actorID: c.UserID, roles: ch.Roles}, members, target); f != nil {
			return struct{}{}, f
		}
		return struct{}{}, nil
	})
	return err
}

// findTarget is the member that a member id or an email points at; nil when there is none.
func findTarget(ctx context.Context, tx db.Handle, members []memberRow, idOrEmail string) (*memberRow, error) {
	userID := ""
	if strings.Contains(idOrEmail, "@") {
		id, _, err := findUserByEmail(ctx, tx, idOrEmail)
		if err != nil {
			return nil, err
		}
		userID = id
	}
	for i, m := range members {
		if m.ID == idOrEmail || (userID != "" && m.UserID == userID) {
			return &members[i], nil
		}
	}
	return nil, nil
}

// assertRoom is a 409 limit_reached when one more member would pass members.max of the organization. An invitation
// holds a seat while it is pending, so withPending counts it: set it when an invitation is created, and leave it off
// when one is accepted (that seat is already held).
func (s *Service) assertRoom(ctx context.Context, tx db.Handle, organizationID string, withPending bool) error {
	ent, err := s.ent.Entitlements(ctx, organizationID)
	if err != nil {
		return err
	}
	if _, ok := ent.Limits[string(limits.MembersMax)]; !ok {
		return nil
	}
	used, err := countMembersOf(ctx, tx, organizationID)
	if err != nil {
		return err
	}
	if withPending {
		pending, err := livePending(ctx, tx, organizationID, "")
		if err != nil {
			return err
		}
		used += int64(len(pending))
	}
	return limits.Effective(ent.Limits).Check(limits.MembersMax, used)
}

// CreateOrganizationInput is the body of create.
type CreateOrganizationInput struct {
	Name, Slug string
	Logo       *string
	Metadata   *string
	// KeepActive leaves the active organization of the session as it is.
	KeepActive bool
}

// Created is a new organization with its first member, the owner.
type Created struct {
	Organization Organization
	Member       Member
}

// Create makes an organization with the caller as its owner and makes it the active one of the session.
func (s *Service) Create(ctx context.Context, c Caller, in CreateOrganizationInput) (Created, error) {
	if err := auth.RequireConfirmedEmail(s.mailer.Configured(), c.EmailVerified); err != nil {
		return Created{}, err
	}
	return run(ctx, s, txmode.ReadWrite, func(ctx context.Context, tx db.Unscoped) (Created, error) {
		if err := s.assertMayCreate(ctx, tx, c, in); err != nil {
			return Created{}, err
		}
		name, f := CheckOrganizationName(in.Name)
		if f != nil {
			return Created{}, f
		}
		id, err := auth.NewID()
		if err != nil {
			return Created{}, err
		}
		now := s.now()
		org, err := addOrg(ctx, tx, InsertOrganizationParams{ID: id, Name: name, Slug: in.Slug, Logo: in.Logo, Metadata: in.Metadata, CreatedAt: now})
		if err != nil {
			return Created{}, err
		}
		m, err := s.addOwner(ctx, tx, c, org, in.KeepActive)
		return Created{Organization: org, Member: m}, err
	})
}

// assertMayCreate is the refusal of a new organization: the limit of organizations of the user, and a slug in use.
func (s *Service) assertMayCreate(ctx context.Context, tx db.Handle, c Caller, in CreateOrganizationInput) error {
	n, err := countOrgsOf(ctx, tx, c.UserID)
	if err != nil {
		return err
	}
	if n >= organizationLimit {
		return refuse(statusForbidden, "YOU_HAVE_REACHED_THE_MAXIMUM_NUMBER_OF_ORGANIZATIONS")
	}
	_, taken, err := orgBySlug(ctx, tx, in.Slug)
	if err == nil && taken {
		err = refuse(statusBadRequest, "ORGANIZATION_ALREADY_EXISTS")
	}
	return err
}

// addOwner makes the caller the owner of a new organization and, unless asked not to, its active one.
func (s *Service) addOwner(ctx context.Context, tx db.Handle, c Caller, org Organization, keepActive bool) (Member, error) {
	if err := s.assertRoom(ctx, tx, org.ID, true); err != nil {
		return Member{}, err
	}
	memberID, err := auth.NewID()
	if err != nil {
		return Member{}, err
	}
	m, err := addMember(ctx, tx, InsertMemberParams{ID: memberID, OrganizationID: org.ID, UserID: c.UserID, Role: creatorRole, CreatedAt: s.now()})
	if err != nil {
		return Member{}, err
	}
	if err := revokeGrants(ctx, tx, c.UserID, org.ID); err != nil {
		return Member{}, err
	}
	if keepActive {
		return m, nil
	}
	return m, setActive(ctx, tx, c.SessionID, org.ID)
}

// SlugAvailable is a 400 when the slug is taken.
func (s *Service) SlugAvailable(ctx context.Context, slug string) error {
	_, err := run(ctx, s, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) (struct{}, error) {
		_, taken, err := orgBySlug(ctx, tx, slug)
		if err == nil && taken {
			err = refuse(statusBadRequest, "ORGANIZATION_SLUG_ALREADY_TAKEN")
		}
		return struct{}{}, err
	})
	return err
}

// UpdateOrganizationInput is the body of update: the fields that are given change.
type UpdateOrganizationInput struct {
	OrganizationID             string
	Name, Slug, Logo, Metadata *string
}

// Update changes the name, slug, logo or metadata of an organization. Owners and admins only.
func (s *Service) Update(ctx context.Context, c Caller, in UpdateOrganizationInput) (Organization, error) {
	id := orgOf(c, in.OrganizationID)
	if id == "" {
		return Organization{}, errOrgNotFound
	}
	return runAudited(ctx, s, id, c.UserID, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder) (Organization, error) {
		m, err := lookup.Need[MemberUser](refuse(statusBadRequest, "USER_IS_NOT_A_MEMBER_OF_THE_ORGANIZATION"))(memberOf(ctx, tx, c.UserID, id))
		if err != nil {
			return Organization{}, err
		}
		if !mayDo(m.Role, auth.Permissions{"organization": {"update"}}) {
			return Organization{}, refuse(statusForbidden, "YOU_ARE_NOT_ALLOWED_TO_UPDATE_THIS_ORGANIZATION")
		}
		p, err := s.updateParams(ctx, tx, id, in)
		if err != nil {
			return Organization{}, err
		}
		before, err := lookup.Need[Organization](errOrgNotFound)(holdOrg(ctx, tx, id))
		if err != nil {
			return Organization{}, err
		}
		after, err := updateOrg(ctx, tx, p)
		if err != nil {
			return Organization{}, err
		}
		return after, rec.Record(ctx, tx, audit.Event{
			Action: audit.OrganizationUpdated, TargetID: id, TargetLabel: after.Name,
			Before: organizationFields(before), After: organizationFields(after),
			Secrets: logoSecrets(before.Logo, after.Logo),
		})
	})
}

// updateParams checks the new slug and name of an update.
func (s *Service) updateParams(ctx context.Context, tx db.Handle, id string, in UpdateOrganizationInput) (UpdateOrganizationParams, error) {
	p := UpdateOrganizationParams{ID: id, Name: in.Name, Slug: in.Slug, Logo: in.Logo, Metadata: in.Metadata}
	if in.Slug != nil {
		other, taken, err := orgBySlug(ctx, tx, *in.Slug)
		if err != nil {
			return p, err
		}
		if taken && other.ID != id {
			return p, refuse(statusBadRequest, "ORGANIZATION_SLUG_ALREADY_TAKEN")
		}
	}
	if in.Name != nil {
		name, f := CheckOrganizationName(*in.Name)
		if f != nil {
			return p, f
		}
		p.Name = &name
	}
	return p, nil
}

// List returns the organizations of the user that are not marked deleted.
func (s *Service) List(ctx context.Context, userID string) ([]Organization, error) {
	return run(ctx, s, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) ([]Organization, error) {
		return liveOrgsOf(ctx, tx, userID)
	})
}

// OrgRef names an organization by id or slug.
type OrgRef struct {
	ID, Slug string
}

// SetActive makes an organization the active one of the session; drop clears it. It answers the organization, or nil
// for none. A user who is not a member of it gets a 403 and their active organization is cleared.
func (s *Service) SetActive(ctx context.Context, c Caller, ref OrgRef, drop bool) (*Organization, error) {
	return runRefusable(ctx, s, func(ctx context.Context, tx db.Unscoped) (*Organization, error, error) {
		return s.setActive(ctx, tx, c, ref, drop)
	})
}

// setActive switches the organization of a session: the organization, or the refusal of runRefusable.
func (s *Service) setActive(ctx context.Context, tx db.Handle, c Caller, ref OrgRef, drop bool) (*Organization, error, error) {
	id := ref.ID
	switch {
	case drop:
		if c.ActiveOrganizationID == "" {
			return nil, nil, nil
		}
		return nil, nil, setActive(ctx, tx, c.SessionID, "")
	case id == "" && ref.Slug == "":
		if c.ActiveOrganizationID == "" {
			return nil, nil, nil
		}
		id = c.ActiveOrganizationID
	case id == "":
		o, err := lookup.Need[Organization](errOrgNotFound)(orgBySlug(ctx, tx, ref.Slug))
		if err != nil {
			return nil, nil, err
		}
		id = o.ID
	}
	if _, ok, err := memberOf(ctx, tx, c.UserID, id); err != nil || !ok {
		if err != nil {
			return nil, nil, err
		}
		return nil, errNotMember, setActive(ctx, tx, c.SessionID, "")
	}
	o, err := lookup.Need[Organization](errOrgNotFound)(orgByID(ctx, tx, id))
	if err != nil {
		return nil, nil, err
	}
	return &o, nil, setActive(ctx, tx, c.SessionID, o.ID)
}

// Full is an organization with its members and invitations.
type Full struct {
	Organization Organization
	Members      []MemberUser
	Invitations  []Invitation
}

// GetFull returns an organization of the caller with its members and the invitations the caller may see; nil when
// no organization is named and none is active.
func (s *Service) GetFull(ctx context.Context, c Caller, ref OrgRef, membersLimit int32) (*Full, error) {
	return runRefusable(ctx, s, func(ctx context.Context, tx db.Unscoped) (*Full, error, error) {
		o, found, err := s.pick(ctx, tx, c, ref)
		if err != nil || !found {
			return nil, nil, err
		}
		m, ok, err := memberOf(ctx, tx, c.UserID, o.ID)
		if err != nil || !ok {
			return nil, errNotMember, s.clearIfNotMember(ctx, tx, c, err)
		}
		full, err := s.loadFull(ctx, tx, o, m, membersLimit)
		return &full, nil, err
	})
}

// clearIfNotMember clears the active organization of a session whose user is not a member of it, and passes err on.
func (s *Service) clearIfNotMember(ctx context.Context, tx db.Handle, c Caller, err error) error {
	if err != nil {
		return err
	}
	return setActive(ctx, tx, c.SessionID, "")
}

// loadFull reads the members and the visible invitations of an organization.
func (s *Service) loadFull(ctx context.Context, tx db.Handle, o Organization, m MemberUser, membersLimit int32) (Full, error) {
	limit := membersLimit
	if limit <= 0 {
		limit = listLimit
	}
	members, err := listMembersOf(ctx, tx, o.ID, limit, 0)
	if err != nil {
		return Full{}, err
	}
	invitations := []Invitation{}
	if canViewInvitations(m.Role) {
		all, err := invitationsOf(ctx, tx, o.ID)
		if err != nil {
			return Full{}, err
		}
		invitations = visibleInvitations(all, m.Role)
	}
	return Full{Organization: o, Members: members, Invitations: invitations}, nil
}

// GetOrganization returns an organization the caller belongs to; nil when none is named and none is active.
func (s *Service) GetOrganization(ctx context.Context, c Caller, ref OrgRef) (*Organization, error) {
	return runRefusable(ctx, s, func(ctx context.Context, tx db.Unscoped) (*Organization, error, error) {
		o, found, err := s.pick(ctx, tx, c, ref)
		if err != nil || !found {
			return nil, nil, err
		}
		if _, ok, err := memberOf(ctx, tx, c.UserID, o.ID); err != nil || !ok {
			return nil, errNotMember, s.clearIfNotMember(ctx, tx, c, err)
		}
		return &o, nil, nil
	})
}

// pick finds the organization a request names, else the active one; false when there is none to look for.
func (s *Service) pick(ctx context.Context, tx db.Handle, c Caller, ref OrgRef) (Organization, bool, error) {
	var o Organization
	var ok bool
	var err error
	switch {
	case ref.Slug != "":
		o, ok, err = orgBySlug(ctx, tx, ref.Slug)
	case ref.ID != "":
		o, ok, err = orgByID(ctx, tx, ref.ID)
	case c.ActiveOrganizationID != "":
		o, ok, err = orgByID(ctx, tx, c.ActiveOrganizationID)
	default:
		return o, false, nil
	}
	if err == nil && !ok {
		err = errOrgNotFound
	}
	return o, err == nil, err
}
