package auth

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/httpserver"
)

type requestPasswordResetBody struct {
	Email *string `json:"email" required:"true"`
}

type resetPasswordBody struct {
	Token       *string `json:"token" required:"true"`
	NewPassword *string `json:"newPassword" required:"true"`
}

type (
	requestPasswordResetIn struct{ Body requestPasswordResetBody }
	resetPasswordIn        struct{ Body resetPasswordBody }
)

// readBody reads the JSON body of a request into body; false when it answered a refusal.
func readBody(w http.ResponseWriter, r *http.Request, body any) bool {
	if f := decodeBody(r, body); f != nil {
		writeFailure(w, f)
		return false
	}
	return true
}

// requestPasswordReset mails a reset link; the answer is the same for an email with no account.
func (rt *routes) requestPasswordReset(w http.ResponseWriter, r *http.Request) {
	if !rt.svc.ResetAvailable() {
		notFound(w, r)
		return
	}
	var body requestPasswordResetBody
	if !readBody(w, r, &body) {
		return
	}
	var f *FailureError
	switch {
	case body.Email == nil:
		f = missing("email")
	case !ValidEmail(*body.Email):
		f = failure(http.StatusBadRequest, "VALIDATION_ERROR", "[body.email] Invalid email address")
	}
	if f != nil {
		writeFailure(w, f)
		return
	}
	if err := rt.svc.RequestPasswordReset(r.Context(), *body.Email); err != nil {
		rt.fail(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, statusBody{Status: true})
}

// resetPassword sets a new password with a reset token and signs this browser in.
func (rt *routes) resetPassword(w http.ResponseWriter, r *http.Request) {
	if !rt.passwordOn() {
		notFound(w, r)
		return
	}
	var body resetPasswordBody
	if !readBody(w, r, &body) {
		return
	}
	if body.Token == nil {
		writeFailure(w, missing("token"))
		return
	}
	if body.NewPassword == nil {
		writeFailure(w, missing("newPassword"))
		return
	}
	in := ResetPasswordInput{Token: *body.Token, NewPassword: *body.NewPassword, Client: rt.client(r)}
	ns, err := rt.svc.ResetPassword(r.Context(), in)
	if err != nil {
		rt.fail(w, r, err)
		return
	}
	rt.answerNewSession(w, ns)
}

// sendVerificationEmail mails a new confirmation link to the user of the session.
func (rt *routes) sendVerificationEmail(w http.ResponseWriter, r *http.Request) {
	if !rt.svc.mailer.Configured() {
		notFound(w, r)
		return
	}
	user, ok := rt.sessionUser(w, r)
	if !ok {
		return
	}
	if err := rt.svc.SendVerificationEmail(r.Context(), user); err != nil {
		rt.fail(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, statusBody{Status: true})
}

// verifyEmail consumes the token of a confirmation link and sends the browser to the app.
func (rt *routes) verifyEmail(w http.ResponseWriter, r *http.Request) {
	email, ok, err := rt.svc.VerifyEmail(r.Context(), r.URL.Query().Get("token"))
	if err != nil {
		rt.fail(w, r, err)
		return
	}
	if !ok {
		redirect(w, "/login?error=INVALID_TOKEN")
		return
	}
	redirect(w, "/?emailVerified=1&email="+url.QueryEscape(email))
}

// sessionUser is the user of the session of the request; false when it answered the refusal (401).
func (rt *routes) sessionUser(w http.ResponseWriter, r *http.Request) (User, bool) {
	sess, err := rt.authn.session(r)
	if err != nil {
		rt.sessionFailure(w, r, err)
		return User{}, false
	}
	return userOfSession(sess), true
}

// answerNewSession sets the cookies of a session that was just started and answers its token and user.
func (rt *routes) answerNewSession(w http.ResponseWriter, ns NewSession) {
	rt.setCookies(w, rt.names.SessionCookies(rt.cfg.Secret, ns.Token, false))
	httpserver.WriteJSON(w, http.StatusOK, tokenBody{ns.Token, userOf(ns.User)})
}

// signUp creates an account with a password; the answer is the same for an email that has an account.
func (rt *routes) signUp(w http.ResponseWriter, r *http.Request) {
	if !rt.svc.PasswordSignupAvailable() {
		notFound(w, r)
		return
	}
	var body signUpBody
	if !readBody(w, r, &body) {
		return
	}
	var f *FailureError
	switch {
	case body.Name == nil:
		f = missing("name")
	case body.Email == nil:
		f = missing("email")
	case body.Password == nil:
		f = missing("password")
	case !ValidEmail(*body.Email):
		f = failure(http.StatusBadRequest, "VALIDATION_ERROR", "[body.email] Invalid email address")
	case strings.TrimSpace(*body.Name) == "":
		f = failure(http.StatusBadRequest, "VALIDATION_ERROR", "[body.name] Too small: expected string to have >=1 characters")
	}
	if f != nil {
		writeFailure(w, f)
		return
	}
	if err := rt.svc.Register(r.Context(), RegisterInput{Name: strings.TrimSpace(*body.Name), Email: *body.Email, Password: *body.Password}); err != nil {
		rt.fail(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, statusBody{Status: true})
}
