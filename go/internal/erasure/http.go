package erasure

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// UserBody is the body of the search, the erase and the cancel routes: the `user.id` as the application sends it,
// compared as is, never trimmed or lower-cased.
type UserBody struct {
	UserID string `json:"userId" minLength:"1" maxLength:"1024" doc:"The user.id of the end user, as the application sends it."`
}

// CountsBody is what exists for the user in one environment.
type CountsBody struct {
	Environment   string `json:"environment"`
	Traces        int    `json:"traces" minimum:"0"`
	Spans         int    `json:"spans" minimum:"0"`
	Conversations int    `json:"conversations" minimum:"0"`
	Turns         int    `json:"turns" minimum:"0"`
	// Scores of source end_user or api with the user as author, the replaced ones included, on any trace.
	Scores int `json:"scores" minimum:"0"`
}

// SharedUserBody is another end-user id marked in the traces of the user.
type SharedUserBody struct {
	Environment string `json:"environment"`
	UserRef     string `json:"userRef"`
	// Turns that resolve to this user; 0 when no turn resolves to it (it is marked on spans only).
	Turns int `json:"turns" minimum:"0"`
	// Conversations are the conversation refs of those turns (the first few).
	Conversations []string `json:"conversations"`
}

// SharedBody is what else the traces of the user hold: the erasure is per trace, so all of it is erased too.
type SharedBody struct {
	Users           []SharedUserBody `json:"users"`
	UsersMore       int              `json:"usersMore" minimum:"0"`
	UnresolvedTurns int              `json:"unresolvedTurns" minimum:"0"`
	Partial         bool             `json:"partial"`
}

// PendingBody is an erasure inside its grace period: hidden now, erased for good at EraseAt.
type PendingBody struct {
	UserID  string `json:"userId"`
	EraseAt string `json:"eraseAt" format:"date-time"`
}

// SearchBody is the response of the search: per-environment rows, the users that share the traces, and the pending
// request, if any.
type SearchBody struct {
	UserID  string                    `json:"userId"`
	Rows    []CountsBody              `json:"rows"`
	Shared  SharedBody                `json:"shared"`
	Pending api.Nullable[PendingBody] `json:"pending"`
}

// ResultBody is the response of the erase and cancel routes.
type ResultBody struct {
	UserID string `json:"userId"`
	Status string `json:"status" enum:"pending,cancelled"`
	// Environments whose data was hidden (erase) or brought back (cancel).
	Environments int `json:"environments" minimum:"0"`
	// EraseAt is the time of the physical erase; null once cancelled.
	EraseAt *string `json:"eraseAt" format:"date-time" nullable:"true"`
}

// PendingItemBody is one pending erasure of the project's list.
type PendingItemBody struct {
	UserID string `json:"userId"`
	// RequestedBy is the name (or the email, when the name is empty) of the member who requested it; null when that
	// member no longer exists.
	RequestedBy *string `json:"requestedBy" nullable:"true"`
	RequestedAt string  `json:"requestedAt" format:"date-time"`
	EraseAt     string  `json:"eraseAt" format:"date-time"`
}

// PendingListBody is the response of the list route: the pending erasures, oldest first.
type PendingListBody struct {
	Erasures []PendingItemBody `json:"erasures"`
}

type (
	projectPath struct {
		ProjectID string `path:"projectId" minLength:"1"`
	}
	userInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		Body      UserBody
	}
	searchOutput  struct{ Body SearchBody }
	resultOutput  struct{ Body ResultBody }
	pendingOutput struct{ Body PendingListBody }
)

// toSearchBody maps a search result to its wire form.
func toSearchBody(r SearchResult) SearchBody {
	rows := make([]CountsBody, len(r.Rows))
	for i, x := range r.Rows {
		rows[i] = CountsBody(x)
	}
	users := make([]SharedUserBody, len(r.Shared.Users))
	for i, u := range r.Shared.Users {
		users[i] = SharedUserBody(u)
	}
	out := SearchBody{
		UserID: r.UserID, Rows: rows,
		Shared: SharedBody{Users: users, UsersMore: r.Shared.UsersMore, UnresolvedTurns: r.Shared.UnresolvedTurns, Partial: r.Shared.Partial},
	}
	if r.Pending != nil {
		out.Pending = api.Some(PendingBody{UserID: r.UserID, EraseAt: wire.ISO(r.Pending.EraseAt)})
	}
	return out
}

func toResultBody(r Result) ResultBody {
	return ResultBody{UserID: r.UserID, Status: r.Status, Environments: r.Environments, EraseAt: wire.ISOPtr(r.EraseAt)}
}

func toPendingListBody(in []PendingErasure) PendingListBody {
	out := make([]PendingItemBody, len(in))
	for i, p := range in {
		out[i] = PendingItemBody{UserID: p.UserID, RequestedBy: p.RequestedBy, RequestedAt: wire.ISO(p.RequestedAt), EraseAt: wire.ISO(p.EraseAt)}
	}
	return PendingListBody{Erasures: out}
}

// scopeOf is the tenant (always the caller's) and project an erasure acts on.
func scopeOf(t guard.Tenant, projectID string) Scope {
	return Scope{TenantID: t.TenantID, ProjectID: projectID}
}

// userAction is the handler of an action on one end user, taken by the signed-in caller.
func userAction(act func(ctx context.Context, scope Scope, userID, by string) (Result, error)) func(context.Context, guard.Tenant, *userInput) (*resultOutput, error) {
	return func(ctx context.Context, t guard.Tenant, in *userInput) (*resultOutput, error) {
		by, err := requireUser(t)
		if err != nil {
			return nil, err
		}
		r, err := act(ctx, scopeOf(t, in.ProjectID), in.Body.UserID, by)
		if err != nil {
			return nil, err
		}
		return &resultOutput{Body: toResultBody(r)}, nil
	}
}

// requireUser is the id of the signed-in user: an erasure records who asked, so a service key cannot.
func requireUser(t guard.Tenant) (string, error) {
	id := tenant.From(t).UserID
	if id == "" {
		return "", apierr.NewForbidden("This action needs a signed-in user")
	}
	return id, nil
}

// endUsers is the declaration of a public operation of the end-user routes; the MCP server exposes none unless it is
// set after.
func endUsers(id, method, path, summary, description string, errs ...apierr.Code) api.Operation {
	return api.Operation{
		ID: id, Method: method, Path: "/projects/{projectId}/end-users" + path, Tags: []string{"End users"},
		Summary: summary, Description: description,
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: false}, Errors: errs,
	}
}

// Register declares the end-user erasure operations on a.
func Register(a *api.API, s *Service) {
	perm := guard.Can("project", "erase")
	search := endUsers("searchEndUser", http.MethodPost, "/search", "What a project holds for one end user",
		"Per environment: traces, spans, conversations, turns and the scores the user gave, and the pending erasure of that user if there is one. Owner and admin only.",
		apierr.NotFound)
	search.MCP = &api.MCP{Expose: true}
	api.Register(a, search, perm, func(ctx context.Context, t guard.Tenant, in *userInput) (*searchOutput, error) {
		r, err := s.Search(ctx, scopeOf(t, in.ProjectID), in.Body.UserID)
		if err != nil {
			return nil, err
		}
		return &searchOutput{Body: toSearchBody(r)}, nil
	})
	api.Register(a, endUsers("eraseEndUser", http.MethodPost, "/erase", "Requests the erasure of one end user's data",
		"The traces where the user appears and the scores the user gave are hidden and erased for good after the grace period; an owner or an admin can cancel until then.",
		apierr.NotFound, apierr.Conflict).AsDestructive(),
		perm, userAction(s.Request))
	api.Register(a, endUsers("cancelEndUserErasure", http.MethodPost, "/erase/cancel", "Cancels the pending erasure of one end user",
		"Inside its grace period: the data comes back.", apierr.NotFound, apierr.Conflict),
		perm, userAction(s.Cancel))
	api.Register(a, endUsers("listEndUserErasures", http.MethodGet, "/erasures", "Pending erasures of a project",
		"Oldest first. Owner and admin only: it lists `user.id` values.", apierr.NotFound),
		perm, func(ctx context.Context, t guard.Tenant, in *projectPath) (*pendingOutput, error) {
			rows, err := s.ListPending(ctx, scopeOf(t, in.ProjectID))
			if err != nil {
				return nil, err
			}
			return &pendingOutput{Body: toPendingListBody(rows)}, nil
		})
}
