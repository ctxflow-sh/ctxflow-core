package auth

import (
	"context"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// providerParam is the {provider} of a callback path: its last segment.
func providerParam(r *http.Request) string { return path.Base(r.URL.Path) }

// ProvidersBody is the 200 body of getAuthProviders.
type ProvidersBody struct {
	Password             bool `json:"password"`
	SetupOpen            bool `json:"setupOpen"`
	SetupAdminConfigured bool `json:"setupAdminConfigured"`
	MagicLink            bool `json:"magicLink"`
	Mail                 bool `json:"mail"`
	Google               bool `json:"google"`
	GitHub               bool `json:"github"`
	// SSO is true when some organization has a verified email domain, so its members can sign in with its identity provider.
	SSO bool `json:"sso"`
	// PasswordReset is true when a forgotten password can be reset by email: password sign-in on and a mail transport set.
	PasswordReset bool `json:"passwordReset"`
	// SignupOpen is true when CTXFLOW_SIGNUP is open: anyone may create an account.
	SignupOpen bool `json:"signupOpen"`
	// PasswordSignup is true when an account can be created with a password at /register: password sign-in on, sign-up open and a mail transport set.
	PasswordSignup bool `json:"passwordSignup"`
	// BaseURL is the public URL of the app (CTXFLOW_BASE_URL), the origin that links to this instance are built on.
	BaseURL string `json:"baseUrl"`
}

type authProvidersOutput struct{ Body ProvidersBody }

// NewAccountBody is the body of setup and join.
type NewAccountBody struct {
	Name     string `json:"name" minLength:"1" maxLength:"100"`
	Email    string `json:"email" format:"email" maxLength:"254"`
	Password string `json:"password" minLength:"12" maxLength:"128"`
}

// JoinBody is the body of join: a new account and the id of the invitation it answers.
type JoinBody struct {
	NewAccountBody
	InvitationID string `json:"invitationId" minLength:"1"`
}

// CreatedAccountBody is the 200 body of setup and join.
type CreatedAccountBody struct {
	UserID string `json:"userId"`
}

type (
	setupInput    struct{ Body NewAccountBody }
	joinInput     struct{ Body JoinBody }
	createdOutput struct{ Body CreatedAccountBody }
)

// PasswordStatusBody is the 200 body of getPasswordStatus.
type PasswordStatusBody struct {
	Enabled bool `json:"enabled"`
	Set     bool `json:"set"`
}

type passwordStatusOutput struct{ Body PasswordStatusBody }

// ResetLinkBody is the 200 body of createPasswordResetLink.
type ResetLinkBody struct {
	URL       string `json:"url"`
	ExpiresAt string `json:"expiresAt" format:"date-time"`
}

type (
	resetLinkInput struct {
		UserID string `path:"userId" minLength:"1"`
	}
	resetLinkOutput struct{ Body ResetLinkBody }
)

// registerAccountOperations declares the operations of the contract that belong to the account flows.
func registerAccountOperations(a *api.API, svc *Accounts, rt *routes) {
	api.Register(a, api.Operation{
		ID: "getAuthProviders", Method: http.MethodGet, Path: "/auth-providers", Tags: []string{"Instance"},
		Summary:  "Sign-in methods that are enabled and whether mail is configured",
		Audience: api.AudienceInternal, Status: api.StatusDone,
	}, guard.None(), func(ctx context.Context, _ guard.Anonymous, _ *struct{}) (*authProvidersOutput, error) {
		p, err := svc.Providers(ctx)
		if err != nil {
			return nil, err
		}
		return &authProvidersOutput{Body: ProvidersBody(p)}, nil
	})

	api.Register(a, api.Operation{
		ID: "createFirstAdmin", Method: http.MethodPost, Path: "/auth/setup", Tags: []string{"Auth"},
		Summary: "Create the first admin account with a password",
		Description: "Public (no session). Allowed only while no user exists and the email is in `CTXFLOW_INSTANCE_ADMINS`, with password sign-in enabled. " +
			"Signs the new user in (session cookie). Refusals: 403 `signup_closed` when password sign-in is off, 403 `not_instance_admin` for an email that the list does not have, " +
			"409 `already_set_up` when a user exists.",
		Audience: api.AudienceInternal, Status: api.StatusDone,
		Errors: []apierr.Code{apierr.SignupClosed, apierr.NotInstanceAdmin, apierr.AlreadySetUp},
	}, guard.None(), func(ctx context.Context, _ guard.Anonymous, in *setupInput) (*createdOutput, error) {
		return rt.createAccount(ctx, NewAccountInput{Name: in.Body.Name, Email: in.Body.Email, Password: in.Body.Password, Entry: EntrySetup})
	})

	api.Register(a, api.Operation{
		ID: "joinWithInvitation", Method: http.MethodPost, Path: "/auth/join", Tags: []string{"Auth"},
		Summary: "Create an account with a password from an invitation",
		Description: "Public (no session). The invitation must be pending, unexpired and sent to the email; the id is the proof. Signs the new user in (session cookie); " +
			"the invitation is then accepted as usual. Every refusal, including an email that already has an account, is the same 403 `signup_closed`.",
		Audience: api.AudienceInternal, Status: api.StatusDone,
		Errors: []apierr.Code{apierr.SignupClosed},
	}, guard.None(), func(ctx context.Context, _ guard.Anonymous, in *joinInput) (*createdOutput, error) {
		return rt.createAccount(ctx, NewAccountInput{
			Name: in.Body.Name, Email: in.Body.Email, Password: in.Body.Password, InvitationID: in.Body.InvitationID, Entry: EntryJoin,
		})
	})

	api.Register(a, api.Operation{
		ID: "getPasswordStatus", Method: http.MethodGet, Path: "/auth/password", Tags: []string{"Auth"},
		Summary:     "Whether the signed-in user can change a password",
		Description: "`enabled`: password sign-in is on for the instance. `set`: the account has a password.",
		Audience:    api.AudienceInternal, Status: api.StatusDone,
	}, guard.Session(), func(ctx context.Context, user guard.SessionUser, _ *struct{}) (*passwordStatusOutput, error) {
		enabled, set, err := svc.PasswordStatus(ctx, user.UserID)
		if err != nil {
			return nil, err
		}
		return &passwordStatusOutput{Body: PasswordStatusBody{Enabled: enabled, Set: set}}, nil
	})

	api.Register(a, api.Operation{
		ID: "createPasswordResetLink", Method: http.MethodPost, Path: "/users/{userId}/password-reset-link", Tags: []string{"Auth"},
		Summary: "Create a password reset link for a user",
		Description: "Instance admins only. The same single-use token as the reset by email: it lasts 30 minutes, works once, and using it signs the user in " +
			"and ends their other sessions. It does not mark the email verified and works without mail. Issuing it does not end the sessions of the user. " +
			"404 when password sign-in is off or the user does not exist; 409 `CREDENTIAL_ACCOUNT_NOT_FOUND` when the user has no password.",
		Audience: api.AudienceInternal, Status: api.StatusDone,
		Errors: []apierr.Code{apierr.NotFound, apierr.NoLocalAccount},
	}, guard.InstanceAdmin(), func(ctx context.Context, _ guard.SessionUser, in *resetLinkInput) (*resetLinkOutput, error) {
		link, err := svc.CreateResetLink(ctx, in.UserID)
		if err != nil {
			return nil, err
		}
		return &resetLinkOutput{Body: ResetLinkBody{URL: link.URL, ExpiresAt: link.ExpiresAt.Format(time.RFC3339)}}, nil
	})
}

// createAccount creates the account and writes the session cookie of the new user.
func (rt *routes) createAccount(ctx context.Context, in NewAccountInput) (*createdOutput, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return nil, apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{"name"}, Message: "expected length >= 1"}})
	}
	in.Client = clientOf(ctx)
	ns, err := rt.svc.SignUp(ctx, in)
	if err != nil {
		return nil, err
	}
	for _, line := range rt.names.SessionCookies(rt.cfg.Secret, ns.Token, ns.DontRemember) {
		addHeader(ctx, "Set-Cookie", line)
	}
	return &createdOutput{Body: CreatedAccountBody{UserID: ns.User.ID}}, nil
}
