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

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/httpserver"
)

// maxBody caps the body of an /api/auth request.
const maxBody = 1 << 20

// Sessions reads the session of a request.
type Sessions interface {
	OpenSession(r *http.Request) (auth.Session, error)
}

type routes struct {
	svc      *Service
	sessions Sessions
	log      *slog.Logger
}

// call is one request of the organization plugin: its raw body, read once so the hooks and the endpoint both see it.
type call struct {
	rt   *routes
	r    *http.Request
	body []byte
}

// RegisterAuth mounts the endpoints of the better-auth organization plugin that the app uses, on the same wire.
func RegisterAuth(a *api.API, svc *Service, sessions Sessions, log *slog.Logger) {
	rt := &routes{svc: svc, sessions: sessions, log: log}
	reg := func(method, path string, h func(*call) (any, error)) {
		api.Raw(a, method, "/api/auth"+path, guard.None(), func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) {
			rt.serve(w, r, path, h)
		})
	}
	reg(http.MethodPost, "/organization/create", rt.create)
	reg(http.MethodPost, "/organization/check-slug", rt.checkSlug)
	reg(http.MethodPost, "/organization/update", rt.update)
	reg(http.MethodPost, "/organization/delete", func(*call) (any, error) { return nil, errDeletionOff })
	reg(http.MethodPost, "/organization/set-active", rt.setActive)
	reg(http.MethodGet, "/organization/list", rt.list)
	reg(http.MethodGet, "/organization/get-full-organization", rt.getFull)
	reg(http.MethodGet, "/organization/get-organization", rt.getOrganization)
	reg(http.MethodGet, "/organization/get-active-member", rt.activeMember)
	reg(http.MethodGet, "/organization/get-active-member-role", rt.activeMemberRole)
	reg(http.MethodGet, "/organization/list-members", rt.listMembers)
	reg(http.MethodPost, "/organization/update-member-role", rt.updateMemberRole)
	reg(http.MethodPost, "/organization/remove-member", rt.removeMember)
	reg(http.MethodPost, "/organization/leave", rt.leave)
	reg(http.MethodPost, "/organization/invite-member", rt.invite)
	reg(http.MethodPost, "/organization/accept-invitation", rt.accept)
	reg(http.MethodPost, "/organization/reject-invitation", rt.reject)
	reg(http.MethodPost, "/organization/cancel-invitation", rt.cancel)
	reg(http.MethodGet, "/organization/get-invitation", rt.getInvitation)
	reg(http.MethodGet, "/organization/list-invitations", rt.listInvitations)
	reg(http.MethodGet, "/organization/list-user-invitations", rt.listUserInvitations)
}

// serve runs the hooks of ctxflow, then the endpoint, and writes the answer.
func (rt *routes) serve(w http.ResponseWriter, r *http.Request, path string, h func(*call) (any, error)) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		rt.fail(w, r, &Failure{Status: http.StatusRequestEntityTooLarge, Message: "Payload too large"})
		return
	}
	c := &call{rt: rt, r: r, body: body}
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

// fail answers an error: a Failure in the shape of better-auth (the SPA's better-auth client reads its message), a
// plan limit as the standard error envelope, a rule of ctxflow as a message, anything else as a logged 500.
func (rt *routes) fail(w http.ResponseWriter, r *http.Request, err error) {
	var f *Failure
	var de *apierr.Error
	switch {
	case errors.As(err, &f):
		body := struct {
			Code    string `json:"code,omitempty"`
			Message string `json:"message"`
		}{f.Code, f.Message}
		writeJSON(w, f.Status, body)
	case errors.As(err, &de) && de.Code == apierr.LimitExceeded:
		writeJSON(w, apierr.Status(de.Code), map[string]any{
			"defined": false, "code": de.Code, "status": apierr.Status(de.Code), "message": de.Message, "data": de.Data,
		})
	case errors.As(err, &de) && (de.Code == apierr.Conflict || de.Code == apierr.Forbidden):
		writeJSON(w, apierr.Status(de.Code), map[string]string{"message": de.Message})
	case errors.As(err, &de) && de.Code == apierr.Unavailable:
		writeJSON(w, apierr.Status(de.Code), map[string]string{"code": string(de.Code), "message": de.Message})
	default:
		rt.log.Error("organizations: request failed", "path", r.URL.Path, "error", err.Error())
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "INTERNAL_SERVER_ERROR", "message": "Internal server error"})
	}
}

// decode reads the JSON body into v; an empty body leaves v as it is.
func (c *call) decode(v any) error {
	if len(bytes.TrimSpace(c.body)) == 0 {
		return nil
	}
	if ct := strings.ToLower(c.r.Header.Get("Content-Type")); !strings.HasPrefix(ct, "application/json") {
		return &Failure{Status: http.StatusUnsupportedMediaType, Code: "UNSUPPORTED_MEDIA_TYPE", Message: "Content-Type must be application/json"}
	}
	if err := json.Unmarshal(c.body, v); err != nil {
		return &Failure{Status: http.StatusBadRequest, Code: "VALIDATION_ERROR", Message: "Invalid JSON body"}
	}
	return nil
}

// missing is the refusal of a required field of the body that is absent.
func missing(field string) *Failure {
	return &Failure{Status: http.StatusBadRequest, Code: "VALIDATION_ERROR", Message: "[body." + field + "] Invalid input: expected string, received undefined"}
}

// caller is the session of the request as a Caller: 401 when there is none.
func (c *call) caller() (Caller, error) {
	sess, err := c.rt.sessions.OpenSession(c.r)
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

// memberChangeBody is the body of the endpoints that change the members.
type memberChangeBody struct {
	OrganizationID  string          `json:"organizationId"`
	MemberID        string          `json:"memberId"`
	MemberIDOrEmail string          `json:"memberIdOrEmail"`
	Role            json.RawMessage `json:"role"`
}

// before runs the hooks of ctxflow that precede the endpoint: an organization marked deleted answers nothing, and the
// last-owner and admin-owner rules run before the checks of better-auth, which answer 400 or 401.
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
	sess, sessErr := c.rt.sessions.OpenSession(c.r)
	active := ""
	if sessErr == nil {
		active = sess.ActiveOrganizationID
	}
	if err := c.rt.svc.AssertLive(c.r.Context(), ids, slugs, active); err != nil {
		return err
	}
	switch path {
	case pathUpdateRole, pathRemove, pathLeave:
	default:
		return nil
	}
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
	return c.rt.svc.AssertMemberChange(c.r.Context(), caller, MemberChange{Path: path, OrganizationID: orgID, Target: target, Roles: rolesOf(change.Role)})
}

func appendNonEmpty(list []string, v string) []string {
	if v == "" {
		return list
	}
	return append(list, v)
}

// rolesOf reads a role value that is a string or a list of strings.
func rolesOf(raw json.RawMessage) []string {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		return many
	}
	return nil
}

func intQuery(r *http.Request, name string) int32 {
	n, err := strconv.ParseInt(r.URL.Query().Get(name), 10, 32)
	if err != nil || n < 0 {
		return 0
	}
	return int32(n)
}

func (rt *routes) create(c *call) (any, error) {
	var b struct {
		Name       *string         `json:"name"`
		Slug       *string         `json:"slug"`
		Logo       *string         `json:"logo"`
		Metadata   json.RawMessage `json:"metadata"`
		KeepActive bool            `json:"keepCurrentActiveOrganization"`
	}
	if err := c.decode(&b); err != nil {
		return nil, err
	}
	for field, v := range map[string]*string{"name": b.Name, "slug": b.Slug} {
		if v == nil {
			return nil, missing(field)
		}
	}
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	var meta *string
	if len(b.Metadata) > 0 && string(b.Metadata) != "null" {
		m := string(b.Metadata)
		meta = &m
	}
	out, err := rt.svc.Create(c.r.Context(), caller, CreateOrganizationInput{Name: *b.Name, Slug: *b.Slug, Logo: b.Logo, Metadata: meta, KeepActive: b.KeepActive})
	if err != nil {
		return nil, err
	}
	o := orgOut(out.Organization)
	return struct {
		orgJSON
		Members []memberJSON `json:"members"`
	}{o, []memberJSON{memberOut(out.Member)}}, nil
}

func (rt *routes) checkSlug(c *call) (any, error) {
	var b struct {
		Slug *string `json:"slug"`
	}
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
	return map[string]bool{"status": true}, nil
}

func (rt *routes) update(c *call) (any, error) {
	var b struct {
		Data struct {
			Name     *string         `json:"name"`
			Slug     *string         `json:"slug"`
			Logo     *string         `json:"logo"`
			Metadata json.RawMessage `json:"metadata"`
		} `json:"data"`
		OrganizationID string `json:"organizationId"`
	}
	if err := c.decode(&b); err != nil {
		return nil, err
	}
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	var meta *string
	if len(b.Data.Metadata) > 0 && string(b.Data.Metadata) != "null" {
		m := string(b.Data.Metadata)
		meta = &m
	}
	o, err := rt.svc.Update(c.r.Context(), caller, UpdateOrganizationInput{
		OrganizationID: b.OrganizationID, Name: b.Data.Name, Slug: b.Data.Slug, Logo: b.Data.Logo, Metadata: meta,
	})
	if err != nil {
		return nil, err
	}
	return orgOut(o), nil
}

func (rt *routes) setActive(c *call) (any, error) {
	var b struct {
		OrganizationID   json.RawMessage `json:"organizationId"`
		OrganizationSlug string          `json:"organizationSlug"`
	}
	if err := c.decode(&b); err != nil {
		return nil, err
	}
	caller, err := c.caller()
	if err != nil {
		return nil, err
	}
	ref := OrgRef{Slug: b.OrganizationSlug}
	clear := string(b.OrganizationID) == "null"
	if len(b.OrganizationID) > 0 && !clear {
		if err := json.Unmarshal(b.OrganizationID, &ref.ID); err != nil {
			return nil, &Failure{Status: http.StatusBadRequest, Code: "VALIDATION_ERROR", Message: "[body.organizationId] Invalid input"}
		}
	}
	o, err := rt.svc.SetActive(c.r.Context(), caller, ref, clear)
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
	return struct {
		orgJSON
		Invitations []invitationJSON `json:"invitations"`
		Members     []memberJSON     `json:"members"`
	}{orgOut(full.Organization), invitationsOut(full.Invitations), membersOut(full.Members)}, nil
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
	return map[string]string{"role": role}, nil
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
	return map[string]any{"members": membersOut(list.Members), "total": list.Total}, nil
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
	m, err := rt.svc.UpdateMemberRole(c.r.Context(), caller, UpdateRoleInput{OrganizationID: b.OrganizationID, MemberID: b.MemberID, Roles: rolesOf(b.Role)})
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
	return map[string]any{"member": memberOut(m)}, nil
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
	var b struct {
		Email          *string         `json:"email"`
		Role           json.RawMessage `json:"role"`
		OrganizationID string          `json:"organizationId"`
		Resend         bool            `json:"resend"`
	}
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
	inv, err := rt.svc.Invite(c.r.Context(), caller, InviteInput{Email: *b.Email, Roles: rolesOf(b.Role), OrganizationID: b.OrganizationID, Resend: b.Resend})
	if err != nil {
		return nil, err
	}
	return invitationOut(inv), nil
}

// invitationBody reads the body of the endpoints that act on one invitation.
func (c *call) invitationBody() (string, error) {
	var b struct {
		InvitationID *string `json:"invitationId"`
	}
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
	return map[string]any{"invitation": invitationOut(out.Invitation), "member": memberOut(out.Member)}, nil
}

func (rt *routes) reject(c *call) (any, error) {
	inv, err := onInvitation(c, rt.svc.Reject)
	if err != nil {
		return nil, err
	}
	return map[string]any{"invitation": invitationOut(inv), "member": nil}, nil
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
	return struct {
		invitationJSON
		OrganizationName string `json:"organizationName"`
		OrganizationSlug string `json:"organizationSlug"`
		InviterEmail     string `json:"inviterEmail"`
	}{invitationOut(d.Invitation), d.OrganizationName, d.OrganizationSlug, d.InviterEmail}, nil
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
	type row struct {
		invitationJSON
		OrganizationName string `json:"organizationName"`
	}
	out := make([]row, len(list))
	for i, r := range list {
		out[i] = row{invitationOut(Invitation{
			ID: r.ID, OrganizationID: r.OrganizationID, Email: r.Email, Role: r.Role, Status: r.Status,
			ExpiresAt: r.ExpiresAt, CreatedAt: r.CreatedAt, InviterID: r.InviterID,
		}), r.OrganizationName}
	}
	return out, nil
}
