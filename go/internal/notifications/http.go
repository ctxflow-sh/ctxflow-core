package notifications

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// ActionBody is a button of a notification.
type ActionBody struct {
	Label string `json:"label"`
	// Href is a path of the web app (it starts with a slash) or an https URL.
	Href string `json:"href"`
}

// NotificationBody is one notification as the signed-in user sees it.
type NotificationBody struct {
	// Ref is opaque and stable while the notification is the same.
	Ref  string `json:"ref"`
	Kind string `json:"kind"`
	// Type is "condition" (a state computed now) or "event" (something that happened).
	Type     string `json:"type" enum:"condition,event"`
	Severity string `json:"severity" enum:"info,warning,critical"`
	// Blocking notifications cannot be archived or deleted.
	Blocking       bool    `json:"blocking"`
	Scope          string  `json:"scope" enum:"instance,organization,environment,user"`
	OrganizationID *string `json:"organizationId" nullable:"true"`
	ProjectID      *string `json:"projectId" nullable:"true"`
	EnvironmentID  *string `json:"environmentId" nullable:"true"`
	Title          string  `json:"title"`
	Body           string  `json:"body"`
	// Actions are the buttons, in the order to show them.
	Actions     []ActionBody `json:"actions" nullable:"false"`
	Occurrences int          `json:"occurrences"`
	CreatedAt   string       `json:"createdAt" format:"date-time"`
	LastAt      string       `json:"lastAt" format:"date-time"`
	ExpiresAt   *string      `json:"expiresAt" format:"date-time" nullable:"true"`
	// ResolvedAt is when what an event reports ended; null while it lasts and for every condition.
	ResolvedAt *string `json:"resolvedAt" format:"date-time" nullable:"true"`
	Read       bool    `json:"read"`
	Archived   bool    `json:"archived"`
}

func toBody(n Notification) NotificationBody {
	return NotificationBody{
		Ref: n.Ref(), Kind: n.Kind, Type: string(n.Type), Severity: string(n.Severity), Blocking: n.Blocking,
		Scope: n.Scope.Name(), OrganizationID: ptrx.NilIfZero(n.Scope.TenantID), ProjectID: ptrx.NilIfZero(n.Scope.ProjectID),
		EnvironmentID: ptrx.NilIfZero(n.Scope.EnvironmentID), Title: n.Title, Body: n.Body,
		Actions: slicesx.Map(n.Actions, func(a Action) ActionBody { return ActionBody(a) }), Occurrences: n.Occurrences, CreatedAt: wire.ISO(n.CreatedAt), LastAt: wire.ISO(n.LastAt),
		ExpiresAt: wire.ISOPtr(n.ExpiresAt), ResolvedAt: wire.ISOPtr(n.ResolvedAt),
		Read: n.Read, Archived: n.Archived,
	}
}

// PageBody is one page of the notifications.
type PageBody struct {
	Items      []NotificationBody `json:"items" nullable:"false"`
	NextCursor *string            `json:"nextCursor" nullable:"true"`
}

// SummaryBody is what the bell and the banner slot show.
type SummaryBody struct {
	// Unread counts the unread notifications of the inbox, Critical the critical ones among them.
	Unread   int `json:"unread"`
	Critical int `json:"critical"`
	// Banner is the blocking notification with the highest priority, read or not; null when there is none.
	Banner api.Nullable[NotificationBody] `json:"banner"`
	// More is how many other blocking notifications are true.
	More int `json:"more"`
}

// PatchBody changes the marks of a notification: at least one field.
type PatchBody struct {
	Read     *bool `json:"read,omitempty"`
	Archived *bool `json:"archived,omitempty"`
	// Deleted false undoes a delete; DELETE stays the only way to delete.
	Deleted *bool `json:"deleted,omitempty" enum:"false"`
}

// ReadAllBody is the result of marking everything read.
type ReadAllBody struct {
	Updated int `json:"updated"`
}

type (
	listInput struct {
		Box      string             `query:"box" enum:"inbox,archived" default:"inbox"`
		Severity string             `query:"severity" enum:"info,warning,critical"`
		Unread   api.Optional[bool] `query:"unread"`
		Cursor   string             `query:"cursor" minLength:"1" maxLength:"512"`
		Limit    int                `query:"limit" default:"20" minimum:"1" maximum:"100"`
	}
	refInput struct {
		Ref string `path:"ref" minLength:"1" maxLength:"512"`
	}
	patchInput struct {
		Ref  string `path:"ref" minLength:"1" maxLength:"512"`
		Body PatchBody
	}
	pageOutput         struct{ Body PageBody }
	summaryOutput      struct{ Body SummaryBody }
	notificationOutput struct{ Body NotificationBody }
	readAllOutput      struct{ Body ReadAllBody }
	emptyOutput        struct{}
)

const (
	listPath = "/notifications"
	itemPath = listPath + "/{ref}"
)

func operation(id, method, path, summary, description string, errs ...apierr.Code) api.Operation {
	return api.Operation{
		ID: id, Method: method, Path: path, Tags: []string{"Notifications"}, Summary: summary, Description: description,
		Audience: api.AudienceInternal, Status: api.StatusDone, Errors: errs,
	}
}

func (s *Service) viewerOf(t guard.SessionTenant) Viewer {
	return s.Viewer(t.User.UserID, t.User.Email, t.User.EmailVerified, t.TenantID)
}

// Register declares the operations of the notification centre on a.
func Register(a *api.API, s *Service) {
	registerReads(a, s)
	registerChanges(a, s)
}

func registerReads(a *api.API, s *Service) {
	api.Register(a, operation("listNotifications", http.MethodGet, listPath, "Notifications of the signed-in user",
		"The conditions that are true now, on the first page only, then the events, newest first."),
		guard.OptionalTenant(), func(ctx context.Context, t guard.SessionTenant, in *listInput) (*pageOutput, error) {
			q := Query{Box: in.Box, Severity: in.Severity, Cursor: in.Cursor, Limit: in.Limit}
			if in.Unread.IsSet {
				q.Unread = &in.Unread.Value
			}
			page, err := s.List(ctx, s.viewerOf(t), q)
			if err != nil {
				return nil, err
			}
			return &pageOutput{Body: PageBody{Items: slicesx.Map(page.Items, toBody), NextCursor: page.NextCursor}}, nil
		})
	api.Register(a, operation("getNotificationSummary", http.MethodGet, listPath+"/summary", "Unread counts and the banner",
		"What the bell and the banner slot show."),
		guard.OptionalTenant(), func(ctx context.Context, t guard.SessionTenant, _ *struct{}) (*summaryOutput, error) {
			summary, err := s.Summary(ctx, s.viewerOf(t))
			if err != nil {
				return nil, err
			}
			body := SummaryBody{Unread: summary.Unread, Critical: summary.Critical, More: summary.More}
			if summary.Banner != nil {
				body.Banner = api.Some(toBody(*summary.Banner))
			}
			return &summaryOutput{Body: body}, nil
		})
}

func registerChanges(a *api.API, s *Service) {
	api.Register(a, operation("updateNotification", http.MethodPatch, itemPath, "Mark a notification",
		"Read or unread, archived or not, or back after a delete (`deleted: false`), for the signed-in user only. "+
			"A blocking notification cannot be archived.",
		apierr.NotFound, apierr.Conflict),
		guard.OptionalTenant(), func(ctx context.Context, t guard.SessionTenant, in *patchInput) (*notificationOutput, error) {
			if in.Body.Read == nil && in.Body.Archived == nil && in.Body.Deleted == nil {
				return nil, apierr.NewValidation([]apierr.ValidationIssue{{Message: "give read, archived or deleted", Path: []any{}}})
			}
			patch := Patch{Read: in.Body.Read, Archived: in.Body.Archived, Restore: in.Body.Deleted != nil}
			n, err := s.Update(ctx, s.viewerOf(t), in.Ref, patch)
			if err != nil {
				return nil, err
			}
			return &notificationOutput{Body: toBody(n)}, nil
		})
	remove := operation("deleteNotification", http.MethodDelete, itemPath, "Delete a notification",
		"Hides it from the signed-in user, until PATCH undoes it. Not for a blocking notification.", apierr.NotFound, apierr.Conflict)
	remove.SuccessStatus = http.StatusNoContent
	api.Register(a, remove, guard.OptionalTenant(), func(ctx context.Context, t guard.SessionTenant, in *refInput) (*emptyOutput, error) {
		if err := s.Delete(ctx, s.viewerOf(t), in.Ref); err != nil {
			return nil, err
		}
		return &emptyOutput{}, nil
	})
	api.Register(a, operation("readAllNotifications", http.MethodPost, listPath+"/read-all", "Mark every notification read",
		"Every unread notification of the inbox the signed-in user sees now."),
		guard.OptionalTenant(), func(ctx context.Context, t guard.SessionTenant, _ *struct{}) (*readAllOutput, error) {
			updated, err := s.ReadAll(ctx, s.viewerOf(t))
			if err != nil {
				return nil, err
			}
			return &readAllOutput{Body: ReadAllBody{Updated: updated}}, nil
		})
}
