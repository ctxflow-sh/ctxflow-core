package organizations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/httpserver"
)

// maxBody caps the body of a request to these routes.
const maxBody = 1 << 20

// Sessions reads the session of a request.
type Sessions interface {
	OpenSession(r *http.Request) (auth.Session, error)
}

type routes struct {
	svc      *Service
	sessions Sessions
	log      *slog.Logger
	// handlers is the endpoint of each path, relative to the organization routes.
	handlers map[string]func(*call) (any, error)
}

// call is one request of the organization plugin: its raw body, read once so the hooks and the endpoint both see it.
type call struct {
	rt   *routes
	r    *http.Request
	body []byte
	// session is the session of the request, read on first use.
	session func() (auth.Session, error)
}

// RegisterAuth mounts the organization operations of the browser session on a, under /api/v1/auth.
func RegisterAuth(a *api.API, svc *Service, sessions Sessions, log *slog.Logger) {
	rt := &routes{svc: svc, sessions: sessions, log: log}
	rt.handlers = map[string]func(*call) (any, error){
		"/organization/delete":                 func(*call) (any, error) { return nil, errDeletionOff },
		"/organization/create":                 rt.create,
		"/organization/check-slug":             rt.checkSlug,
		"/organization/update":                 rt.update,
		"/organization/set-active":             rt.setActive,
		"/organization/list":                   rt.list,
		"/organization/get-full-organization":  rt.getFull,
		"/organization/get-organization":       rt.getOrganization,
		"/organization/get-active-member":      rt.activeMember,
		"/organization/get-active-member-role": rt.activeMemberRole,
		"/organization/list-members":           rt.listMembers,
		"/organization/update-member-role":     rt.updateMemberRole,
		"/organization/remove-member":          rt.removeMember,
		"/organization/leave":                  rt.leave,
		"/organization/invite-member":          rt.invite,
		"/organization/accept-invitation":      rt.accept,
		"/organization/reject-invitation":      rt.reject,
		"/organization/cancel-invitation":      rt.cancel,
		"/organization/get-invitation":         rt.getInvitation,
		"/organization/list-invitations":       rt.listInvitations,
		"/organization/list-user-invitations":  rt.listUserInvitations,
	}
	api.Raw(a, http.MethodPost, "/api/v1/auth/organization/delete", guard.None(), func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) {
		rt.serve(w, r, "/organization/delete", rt.handlers["/organization/delete"])
	})
	get, post := http.MethodGet, http.MethodPost
	wireOp[createIn, out[createdOrgJSON]](a, rt, "createOrganization", post, "/organization/create", "Create an organization and join it as its owner")
	wireOp[slugIn, out[statusJSON]](a, rt, "checkOrganizationSlug", post, "/organization/check-slug", "Whether an organization slug is free")
	wireOp[updateIn, out[OrgJSON]](a, rt, "updateOrganization", post, "/organization/update", "Rename an organization or change its slug or logo")
	wireOp[setActiveIn, out[api.Nullable[OrgJSON]]](a, rt, "setActiveOrganization", post, "/organization/set-active", "Make an organization the active one of the session")
	wireOp[noInput, out[[]OrgJSON]](a, rt, "listOrganizations", get, "/organization/list", "Organizations of the signed-in user")
	wireOp[fullIn, out[api.Nullable[fullOrgJSON]]](a, rt, "getFullOrganization", get, "/organization/get-full-organization", "An organization with its members and invitations")
	wireOp[orgQueryIn, out[api.Nullable[OrgJSON]]](a, rt, "getOrganizationOfSession", get, "/organization/get-organization", "An organization of the signed-in user")
	wireOp[noInput, out[memberUserJSON]](a, rt, "getActiveMember", get, "/organization/get-active-member", "The membership of the user in the active organization")
	wireOp[roleIn, out[roleJSON]](a, rt, "getActiveMemberRole", get, "/organization/get-active-member-role", "The role of a member of an organization")
	wireOp[membersIn, out[memberListJSON]](a, rt, "listMembers", get, "/organization/list-members", "Members of an organization")
	wireOp[memberIn, out[MemberJSON]](a, rt, "updateMemberRole", post, "/organization/update-member-role", "Change the role of a member")
	wireOp[memberIn, out[removedMemberJSON]](a, rt, "removeMember", post, "/organization/remove-member", "Remove a member from an organization")
	wireOp[memberIn, out[memberUserJSON]](a, rt, "leaveOrganization", post, "/organization/leave", "Leave an organization")
	wireOp[inviteIn, out[InvitationJSON]](a, rt, "inviteMember", post, "/organization/invite-member", "Invite an email to an organization")
	wireOp[invIDIn, out[acceptedJSON]](a, rt, "acceptInvitation", post, "/organization/accept-invitation", "Accept an invitation sent to the signed-in user")
	wireOp[invIDIn, out[acceptedJSON]](a, rt, "rejectInvitation", post, "/organization/reject-invitation", "Reject an invitation sent to the signed-in user")
	wireOp[invIDIn, out[InvitationJSON]](a, rt, "cancelInvitation", post, "/organization/cancel-invitation", "Cancel a pending invitation")
	wireOp[invitationIn, out[invitationDetailJSON]](a, rt, "getInvitation", get, "/organization/get-invitation", "A pending invitation sent to the signed-in user")
	wireOp[invitationsIn, out[[]InvitationJSON]](a, rt, "listInvitations", get, "/organization/list-invitations", "Pending invitations of an organization")
	wireOp[noInput, out[[]userInvitationJSON]](a, rt, "listUserInvitations", get, "/organization/list-user-invitations", "Invitations sent to the signed-in user")
}

// serve runs the hooks of ctxflow, then the endpoint, and writes the answer.
func (rt *routes) serve(w http.ResponseWriter, r *http.Request, path string, h func(*call) (any, error)) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		rt.fail(w, r, &FailureError{Status: http.StatusRequestEntityTooLarge, Message: "Payload too large"})
		return
	}
	c := &call{rt: rt, r: r, body: body, session: sync.OnceValues(func() (auth.Session, error) { return rt.sessions.OpenSession(r) })}
	if err := c.before(path); err != nil {
		rt.fail(w, r, err)
		return
	}
	out, err := h(c)
	if err != nil {
		rt.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Cache-Control", "private, no-store")
	httpserver.WriteJSON(w, status, v)
}

// fail answers an error with the error envelope: a FailureError with its code (the code of its status when it has none), a
// plan limit with its data, a rule of ctxflow with its message, anything else as a logged 500.
func (rt *routes) fail(w http.ResponseWriter, r *http.Request, err error) {
	var f *FailureError
	var de *apierr.Error
	switch {
	case errors.As(err, &f):
		api.WriteError(w, api.ErrorBody{Status: f.Status, Code: f.Code, Message: f.Message})
	case errors.As(err, &de) && de.Code == apierr.LimitExceeded:
		api.WriteError(w, api.ErrorBody{Status: apierr.Status(de.Code), Code: string(de.Code), Message: de.Message, Data: de.Data})
	case errors.As(err, &de) && (de.Code == apierr.Conflict || de.Code == apierr.Forbidden || de.Code == apierr.Unavailable):
		api.WriteError(w, api.ErrorBody{Status: apierr.Status(de.Code), Code: string(de.Code), Message: de.Message})
	default:
		rt.log.Error("organizations: request failed", "path", r.URL.Path, "error", err.Error())
		api.WriteError(w, api.ErrorBody{Status: http.StatusInternalServerError, Message: "Internal server error"})
	}
}

// decode reads the JSON body into v; an empty body leaves v as it is.
func (c *call) decode(v any) error {
	if len(bytes.TrimSpace(c.body)) == 0 {
		return nil
	}
	if ct := strings.ToLower(c.r.Header.Get("Content-Type")); !strings.HasPrefix(ct, "application/json") {
		return &FailureError{Status: http.StatusUnsupportedMediaType, Code: "UNSUPPORTED_MEDIA_TYPE", Message: "Content-Type must be application/json"}
	}
	if err := json.Unmarshal(c.body, v); err != nil {
		return &FailureError{Status: http.StatusBadRequest, Code: "VALIDATION_ERROR", Message: "Invalid JSON body"}
	}
	return nil
}

// missing is the refusal of a required field of the body that is absent.
func missing(field string) *FailureError {
	return &FailureError{Status: http.StatusBadRequest, Code: "VALIDATION_ERROR", Message: "[body." + field + "] Invalid input: expected string, received undefined"}
}

// caller is the session of the request as a Caller: 401 when there is none.
func (c *call) caller() (Caller, error) {
	sess, err := c.session()
	if err != nil {
		var de *apierr.Error
		if errors.As(err, &de) && de.Code == apierr.Unauthorized {
			return Caller{}, errUnauthenticated
		}
		return Caller{}, err
	}
	return Caller{
		UserID: sess.UserID, Email: sess.Email, EmailVerified: sess.EmailVerified, SessionID: sess.ID, ActiveOrganizationID: sess.ActiveOrganizationID,
	}, nil
}

// refs are the organization an endpoint names in its body or query.
type refs struct {
	OrganizationID   string `json:"organizationId"`
	OrganizationSlug string `json:"organizationSlug"`
}

// before runs the hooks of ctxflow that precede the endpoint: an organization marked deleted answers nothing, and the
// last-owner and admin-owner rules run before the checks of the roles, which answer 400 or 401.
func (c *call) before(path string) error {
	if !strings.HasPrefix(path, "/organization/") {
		return nil
	}
	var ids, slugs []string
	var body refs
	if json.Unmarshal(c.body, &body) == nil {
		ids, slugs = appendNonEmpty(ids, body.OrganizationID), appendNonEmpty(slugs, body.OrganizationSlug)
	}
	q := c.r.URL.Query()
	ids, slugs = appendNonEmpty(ids, q.Get("organizationId")), appendNonEmpty(slugs, q.Get("organizationSlug"))
	sess, sessErr := c.session()
	active := ""
	if sessErr == nil {
		active = sess.ActiveOrganizationID
	}
	if err := c.rt.svc.AssertLive(c.r.Context(), ids, slugs, active); err != nil {
		return err
	}
	return c.assertMemberChange(path)
}

// assertMemberChange runs the member rules before the endpoints that change the members of an organization.
func (c *call) assertMemberChange(path string) error {
	switch path {
	case pathUpdateRole, pathRemove, pathLeave:
	default:
		return nil
	}
	sess, sessErr := c.session()
	var change memberChangeBody
	if sessErr != nil || json.Unmarshal(c.body, &change) != nil {
		return nil // no session or a body that does not fit: the endpoint answers 401 or 400 itself
	}
	orgID := change.OrganizationID
	if orgID == "" {
		orgID = sess.ActiveOrganizationID
	}
	if orgID == "" {
		return nil
	}
	target := change.MemberIDOrEmail
	if target == "" {
		target = change.MemberID
	}
	caller := Caller{UserID: sess.UserID, SessionID: sess.ID, ActiveOrganizationID: sess.ActiveOrganizationID}
	return c.rt.svc.AssertMemberChange(c.r.Context(), caller, MemberChange{Path: path, OrganizationID: orgID, Target: target, Roles: roleList(change.Role)})
}

func appendNonEmpty(list []string, v string) []string {
	if v == "" {
		return list
	}
	return append(list, v)
}

// roleList is the roles a body names: its one role, or none.
func roleList(role string) []string {
	if role == "" {
		return nil
	}
	return []string{role}
}

func intQuery(r *http.Request, name string) int32 {
	n, err := strconv.ParseInt(r.URL.Query().Get(name), 10, 32)
	if err != nil || n < 0 {
		return 0
	}
	return int32(n)
}

func (rt *routes) create(c *call) (any, error) {
	var b createBody
	if err := c.decode(&b); err != nil {
		return nil, err
	}
	if b.Name == nil {
		return nil, missing("name")
	}
	if b.Slug == nil {
		return nil, missing("slug")
	}
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	out, err := rt.svc.Create(c.r.Context(), caller, CreateOrganizationInput{Name: *b.Name, Slug: *b.Slug, Logo: b.Logo, KeepActive: b.KeepActive})
	if err != nil {
		return nil, err
	}
	return createdOrgJSON{orgOut(out.Organization), []MemberJSON{memberOut(out.Member)}}, nil
}

func (rt *routes) checkSlug(c *call) (any, error) {
	var b slugBody
	if err := c.decode(&b); err != nil {
		return nil, err
	}
	if b.Slug == nil {
		return nil, missing("slug")
	}
	if _, err := c.caller(); err != nil {
		return nil, err
	}
	if err := rt.svc.SlugAvailable(c.r.Context(), *b.Slug); err != nil {
		return nil, err
	}
	return statusJSON{Status: true}, nil
}

func (rt *routes) update(c *call) (any, error) {
	var b updateBody
	if err := c.decode(&b); err != nil {
		return nil, err
	}
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	o, err := rt.svc.Update(c.r.Context(), caller, UpdateOrganizationInput{
		OrganizationID: b.OrganizationID, Name: b.Data.Name, Slug: b.Data.Slug, Logo: b.Data.Logo,
	})
	if err != nil {
		return nil, err
	}
	return orgOut(o), nil
}

func (rt *routes) setActive(c *call) (any, error) {
	var b setActiveBody
	if err := c.decode(&b); err != nil {
		return nil, err
	}
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	ref := OrgRef{Slug: b.OrganizationSlug}
	drop := b.OrganizationID.Set && b.OrganizationID.Value == nil
	if b.OrganizationID.Value != nil {
		ref.ID = *b.OrganizationID.Value
	}
	o, err := rt.svc.SetActive(c.r.Context(), caller, ref, drop)
	if err != nil || o == nil {
		return nil, err
	}
	return orgOut(*o), nil
}

func (rt *routes) list(c *call) (any, error) {
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	list, err := rt.svc.List(c.r.Context(), caller.UserID)
	if err != nil {
		return nil, err
	}
	return orgsOut(list), nil
}

func refOf(r *http.Request) OrgRef {
	q := r.URL.Query()
	return OrgRef{ID: q.Get("organizationId"), Slug: q.Get("organizationSlug")}
}

func (rt *routes) getFull(c *call) (any, error) {
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	full, err := rt.svc.GetFull(c.r.Context(), caller, refOf(c.r), intQuery(c.r, "membersLimit"))
	if err != nil || full == nil {
		return nil, err
	}
	return fullOrgJSON{orgOut(full.Organization), invitationsOut(full.Invitations), membersOut(full.Members)}, nil
}

func (rt *routes) getOrganization(c *call) (any, error) {
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	o, err := rt.svc.GetOrganization(c.r.Context(), caller, refOf(c.r))
	if err != nil || o == nil {
		return nil, err
	}
	return orgOut(*o), nil
}

func (rt *routes) activeMember(c *call) (any, error) {
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	m, err := rt.svc.ActiveMember(c.r.Context(), caller)
	if err != nil {
		return nil, err
	}
	return memberUserOut(m), nil
}

func (rt *routes) activeMemberRole(c *call) (any, error) {
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	role, err := rt.svc.ActiveMemberRole(c.r.Context(), caller, refOf(c.r), c.r.URL.Query().Get("userId"))
	if err != nil {
		return nil, err
	}
	return roleJSON{Role: role}, nil
}

func (rt *routes) listMembers(c *call) (any, error) {
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	list, err := rt.svc.ListMembers(c.r.Context(), caller, refOf(c.r), intQuery(c.r, "limit"), intQuery(c.r, "offset"))
	if err != nil {
		return nil, err
	}
	return memberListJSON{Members: membersOut(list.Members), Total: list.Total}, nil
}

func (rt *routes) updateMemberRole(c *call) (any, error) {
	var b memberChangeBody
	if err := c.decode(&b); err != nil {
		return nil, err
	}
	if b.MemberID == "" {
		return nil, missing("memberId")
	}
	if len(b.Role) == 0 {
		return nil, missing("role")
	}
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	m, err := rt.svc.UpdateMemberRole(c.r.Context(), caller, UpdateRoleInput{OrganizationID: b.OrganizationID, MemberID: b.MemberID, Roles: roleList(b.Role)})
	if err != nil {
		return nil, err
	}
	return memberOut(m), nil
}

func (rt *routes) removeMember(c *call) (any, error) {
	var b memberChangeBody
	if err := c.decode(&b); err != nil {
		return nil, err
	}
	if b.MemberIDOrEmail == "" {
		return nil, missing("memberIdOrEmail")
	}
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	m, err := rt.svc.RemoveMember(c.r.Context(), caller, b.OrganizationID, b.MemberIDOrEmail)
	if err != nil {
		return nil, err
	}
	return removedMemberJSON{Member: memberOut(m)}, nil
}

func (rt *routes) leave(c *call) (any, error) {
	var b memberChangeBody
	if err := c.decode(&b); err != nil {
		return nil, err
	}
	if b.OrganizationID == "" {
		return nil, missing("organizationId")
	}
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	m, err := rt.svc.Leave(c.r.Context(), caller, b.OrganizationID)
	if err != nil {
		return nil, err
	}
	return memberUserOut(m), nil
}

func (rt *routes) invite(c *call) (any, error) {
	var b inviteBody
	if err := c.decode(&b); err != nil {
		return nil, err
	}
	if b.Email == nil {
		return nil, missing("email")
	}
	if len(b.Role) == 0 {
		return nil, missing("role")
	}
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	inv, err := rt.svc.Invite(c.r.Context(), caller, InviteInput{Email: *b.Email, Roles: roleList(b.Role), OrganizationID: b.OrganizationID, Resend: b.Resend})
	if err != nil {
		return nil, err
	}
	return invitationOut(inv), nil
}

// invitationBody reads the body of the endpoints that act on one invitation.
func (c *call) invitationBody() (string, error) {
	var b invitationIDBody
	if err := c.decode(&b); err != nil {
		return "", err
	}
	if b.InvitationID == nil {
		return "", missing("invitationId")
	}
	return *b.InvitationID, nil
}

// onInvitation reads the invitation id of the body and runs act as the caller on it.
func onInvitation[T any](c *call, act func(ctx context.Context, caller Caller, invitationID string) (T, error)) (T, error) {
	var zero T
	id, err := c.invitationBody()
	if err != nil {
		return zero, err
	}
	caller, err := c.caller()
	if err != nil {
		return zero, err
	}
	return act(c.r.Context(), caller, id)
}

func (rt *routes) accept(c *call) (any, error) {
	out, err := onInvitation(c, rt.svc.Accept)
	if err != nil {
		return nil, err
	}
	return acceptedJSON{Invitation: invitationOut(out.Invitation), Member: api.Some(memberOut(out.Member))}, nil
}

func (rt *routes) reject(c *call) (any, error) {
	inv, err := onInvitation(c, rt.svc.Reject)
	if err != nil {
		return nil, err
	}
	return acceptedJSON{Invitation: invitationOut(inv)}, nil
}

func (rt *routes) cancel(c *call) (any, error) {
	inv, err := onInvitation(c, rt.svc.Cancel)
	if err != nil {
		return nil, err
	}
	return invitationOut(inv), nil
}

func (rt *routes) getInvitation(c *call) (any, error) {
	id := c.r.URL.Query().Get("id")
	if id == "" {
		return nil, missing("id")
	}
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	d, err := rt.svc.GetInvitation(c.r.Context(), caller, id)
	if err != nil {
		return nil, err
	}
	return invitationDetailJSON{invitationOut(d.Invitation), d.OrganizationName, d.OrganizationSlug, d.InviterEmail}, nil
}

func (rt *routes) listInvitations(c *call) (any, error) {
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	list, err := rt.svc.ListInvitations(c.r.Context(), caller, c.r.URL.Query().Get("organizationId"))
	if err != nil {
		return nil, err
	}
	return invitationsOut(list), nil
}

func (rt *routes) listUserInvitations(c *call) (any, error) {
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	list, err := rt.svc.ListUserInvitations(c.r.Context(), caller)
	if err != nil {
		return nil, err
	}
	out := make([]userInvitationJSON, len(list))
	for i, r := range list {
		out[i] = userInvitationJSON{invitationOut(Invitation{
			ID: r.ID, OrganizationID: r.OrganizationID, Email: r.Email, Role: r.Role, Status: r.Status,
			ExpiresAt: r.ExpiresAt, CreatedAt: r.CreatedAt, InviterID: r.InviterID,
		}), r.OrganizationName}
	}
	return out, nil
}
