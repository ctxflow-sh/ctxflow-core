package organizations

import (
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
)

// The bodies and answers of the organization operations of the browser session, as the contract describes them.
// The handlers read and write these types, so what the document says is what goes over the wire.

type createBody struct {
	Name       *string `json:"name" required:"true" minLength:"1"`
	Slug       *string `json:"slug" required:"true" minLength:"1"`
	Logo       *string `json:"logo,omitempty"`
	KeepActive bool    `json:"keepCurrentActiveOrganization,omitempty"`
}

type slugBody struct {
	Slug *string `json:"slug" required:"true"`
}

type updateData struct {
	Name *string `json:"name,omitempty"`
	Slug *string `json:"slug,omitempty"`
	Logo *string `json:"logo,omitempty"`
}

type updateBody struct {
	Data           updateData `json:"data"`
	OrganizationID string     `json:"organizationId,omitempty"`
}

type setActiveBody struct {
	// OrganizationID is the organization to work in; null leaves no active organization.
	OrganizationID   api.Maybe[string] `json:"organizationId,omitempty"`
	OrganizationSlug string            `json:"organizationSlug,omitempty"`
}

// memberChangeBody is the body of the endpoints that change the members.
type memberChangeBody struct {
	OrganizationID  string `json:"organizationId,omitempty"`
	MemberID        string `json:"memberId,omitempty"`
	MemberIDOrEmail string `json:"memberIdOrEmail,omitempty"`
	Role            string `json:"role,omitempty"`
}

type inviteBody struct {
	Email          *string `json:"email" required:"true"`
	Role           string  `json:"role" required:"true"`
	OrganizationID string  `json:"organizationId,omitempty"`
	Resend         bool    `json:"resend,omitempty"`
}

type invitationIDBody struct {
	InvitationID *string `json:"invitationId" required:"true"`
}

type statusJSON struct {
	Status bool `json:"status"`
}

type roleJSON struct {
	Role string `json:"role"`
}

type memberListJSON struct {
	Members []memberUserJSON `json:"members" nullable:"false"`
	Total   int64            `json:"total"`
}

type removedMemberJSON struct {
	Member MemberJSON `json:"member"`
}

type acceptedJSON struct {
	Invitation InvitationJSON           `json:"invitation"`
	Member     api.Nullable[MemberJSON] `json:"member"`
}

type createdOrgJSON struct {
	OrgJSON
	Members []MemberJSON `json:"members" nullable:"false"`
}

type fullOrgJSON struct {
	OrgJSON
	Invitations []InvitationJSON `json:"invitations" nullable:"false"`
	Members     []memberUserJSON `json:"members" nullable:"false"`
}

type invitationDetailJSON struct {
	InvitationJSON
	OrganizationName string `json:"organizationName"`
	OrganizationSlug string `json:"organizationSlug"`
	InviterEmail     string `json:"inviterEmail"`
}

type userInvitationJSON struct {
	InvitationJSON
	OrganizationName string `json:"organizationName"`
}

// OrgQuery names the organization of a request by id or slug.
type OrgQuery struct {
	OrganizationID   string `query:"organizationId"`
	OrganizationSlug string `query:"organizationSlug"`
}

// The request shapes of the operations the contract shows.
type (
	noInput     struct{}
	createIn    struct{ Body createBody }
	slugIn      struct{ Body slugBody }
	updateIn    struct{ Body updateBody }
	setActiveIn struct{ Body setActiveBody }
	memberIn    struct{ Body memberChangeBody }
	inviteIn    struct{ Body inviteBody }
	invIDIn     struct{ Body invitationIDBody }
	orgQueryIn  struct{ OrgQuery }
	fullIn      struct {
		OrgQuery
		MembersLimit int32 `query:"membersLimit"`
	}
	roleIn struct {
		OrgQuery
		UserID string `query:"userId"`
	}
	membersIn struct {
		OrgQuery
		Limit  int32 `query:"limit"`
		Offset int32 `query:"offset"`
	}
	invitationIn struct {
		ID string `query:"id"`
	}
	invitationsIn struct {
		OrganizationID string `query:"organizationId"`
	}
)

// out is the answer type of an operation: its body.
type out[T any] struct{ Body T }

// readStatuses and writeStatuses are the statuses of the errors the organization operations answer (the account edge
// answers 403 for a foreign origin and 429 for a busy client address).
var (
	readStatuses  = []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusTooManyRequests, http.StatusServiceUnavailable}
	writeStatuses = []int{
		http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
		http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusTooManyRequests, http.StatusServiceUnavailable,
	}
)

// wireOp declares one organization operation of the browser session. path is relative to the organization routes.
func wireOp[I, O any](a *api.API, rt *routes, id, method, path, summary string) {
	h := rt.handlers[path]
	statuses := writeStatuses
	if method == http.MethodGet {
		statuses = readStatuses
	}
	api.RegisterWire[guard.Anonymous, I, O](a, api.Operation{
		ID: id, Method: method, Path: "/auth" + path, Tags: []string{"Organizations"}, Summary: summary,
		Audience: api.AudienceInternal, Status: api.StatusDone, Statuses: statuses,
	}, guard.None(), func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) { rt.serve(w, r, path, h) })
}
