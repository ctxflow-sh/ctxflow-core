package auth

import (
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
)

// The bodies and answers of the account operations of the browser session, as the contract describes them. The
// handlers read and write these types, so what the document says is what goes over the wire.

type signInEmailBody struct {
	Email       *string `json:"email" required:"true"`
	Password    *string `json:"password" required:"true"`
	CallbackURL string  `json:"callbackURL,omitempty"`
	RememberMe  *bool   `json:"rememberMe,omitempty"`
}

type changePasswordBody struct {
	Current *string `json:"currentPassword" required:"true"`
	New     *string `json:"newPassword" required:"true"`
}

type magicLinkBody struct {
	Email              *string `json:"email" required:"true"`
	Name               string  `json:"name,omitempty"`
	CallbackURL        string  `json:"callbackURL,omitempty"`
	NewUserCallbackURL string  `json:"newUserCallbackURL,omitempty"`
	ErrorCallbackURL   string  `json:"errorCallbackURL,omitempty"`
	// Intent is "signin" (default: an email with no account gets a notice, not an account) or "signup".
	Intent string `json:"intent,omitempty" enum:"signin,signup"`
}

type signUpBody struct {
	Name     *string `json:"name" required:"true"`
	Email    *string `json:"email" required:"true"`
	Password *string `json:"password" required:"true"`
}

type deleteUserBody struct {
	CallbackURL string `json:"callbackURL,omitempty"`
}

type signInSocialBody struct {
	Provider           *string `json:"provider" required:"true"`
	CallbackURL        string  `json:"callbackURL,omitempty"`
	NewUserCallbackURL string  `json:"newUserCallbackURL,omitempty"`
	ErrorCallbackURL   string  `json:"errorCallbackURL,omitempty"`
	DisableRedirect    bool    `json:"disableRedirect,omitempty"`
	// Intent is "signin" (default: an email with no account is refused as no_account) or "signup".
	Intent string `json:"intent,omitempty" enum:"signin,signup"`
}

type sessionBody struct {
	Session sessionJSON `json:"session"`
	User    userJSON    `json:"user"`
}

type signInBody struct {
	Redirect bool     `json:"redirect"`
	Token    string   `json:"token"`
	URL      string   `json:"url,omitempty"`
	User     userJSON `json:"user"`
}

type tokenBody struct {
	Token string   `json:"token"`
	User  userJSON `json:"user"`
}

type successBody struct {
	Success bool `json:"success"`
}

type statusBody struct {
	Status bool `json:"status"`
}

type messageBody struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

type socialStartBody struct {
	URL      string `json:"url"`
	Redirect bool   `json:"redirect"`
}

// The request and answer shapes of the operations the contract shows.
type (
	noBody           struct{}
	signInEmailIn    struct{ Body signInEmailBody }
	signUpIn         struct{ Body signUpBody }
	changePasswordIn struct{ Body changePasswordBody }
	magicLinkIn      struct{ Body magicLinkBody }
	deleteUserIn     struct{ Body deleteUserBody }
	signInSocialIn   struct{ Body signInSocialBody }

	// sessionOut is the session, or null when the cookie names none.
	sessionOut     struct{ Body api.Nullable[sessionBody] }
	signInOut      struct{ Body signInBody }
	tokenOut       struct{ Body tokenBody }
	successOut     struct{ Body successBody }
	statusOut      struct{ Body statusBody }
	messageOut     struct{ Body messageBody }
	socialStartOut struct{ Body socialStartBody }
)

// wireAuth declares one account operation of the browser session; path is relative to /api/v1/auth and statuses are
// the statuses of the errors it answers.
func wireAuth[I, O any](a *api.API, id, method, path, summary string, statuses []int, h func(http.ResponseWriter, *http.Request)) {
	api.RegisterWire[guard.Anonymous, I, O](a, api.Operation{
		ID: id, Method: method, Path: "/auth" + path, Tags: []string{"Account"}, Summary: summary,
		Audience: api.AudienceInternal, Status: api.StatusDone, Statuses: statuses,
	}, guard.None(), func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) { h(w, r) })
}

// The statuses of the errors of the account operations: the rules of each (400, 401, 404, 409), the edge (403 for a
// foreign origin, 429 for a busy client address), the body limits (413, 415) and a database limit (503).
var (
	sessionStatuses = []int{http.StatusServiceUnavailable}
	signOutStatuses = []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable}
	bodyStatuses    = []int{
		http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
		http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusTooManyRequests, http.StatusServiceUnavailable,
	}
)
