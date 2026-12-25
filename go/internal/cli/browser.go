package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/cli/browser"
	"golang.org/x/oauth2"
)

// loginWait is the longest login waits for the browser.
const loginWait = 10 * time.Minute

// openBrowser opens address in the browser of the user, without waiting: the address is printed too, so a failure is
// not one of the login.
func openBrowser(address string) {
	// What the browser writes must not mix with the output of the command.
	discard, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return
	}
	browser.Stdout, browser.Stderr = discard, discard
	go func() { _ = browser.OpenURL(address) }()
}

// browserLogin signs in through the browser (authorization code with PKCE) and stores the session. The lock of the
// store is not held while the browser is waited for.
func (p Program) browserLogin(ctx context.Context, target loginTarget) error {
	as, err := discover(ctx, target.to)
	if err != nil {
		return err
	}
	verifier, state := oauth2.GenerateVerifier(), oauth2.GenerateVerifier()
	p.secrets.hide(verifier)
	local, err := listen(ctx, state, target.to.login())
	if err != nil {
		return err
	}
	defer local.close()
	config := oauth2.Config{
		ClientID: oauthClientID, RedirectURL: local.redirect, Scopes: []string{scopeAPI, scopeOffline},
		Endpoint: oauth2.Endpoint{AuthURL: as.authorize},
	}
	address := config.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier),
		oauth2.SetAuthURLParam("resource", as.resource))
	notices := target.notices
	notices.notice("Opening your browser to sign in to " + target.to.base)
	notices.notice("If it does not open, visit this address on this computer:\n  " + address)
	notices.notice("A browser on another computer cannot come back here: use \"" +
		target.to.login("--"+flagWithToken) + "\" instead.")
	openBrowser(address)
	notices.notice("Waiting for your approval (Ctrl+C to cancel)…")

	v, err := local.wait(ctx, loginWait)
	if err != nil {
		return err
	}
	who, placed, err := p.complete(ctx, target, as, v.query, url.Values{
		"grant_type": {"authorization_code"}, "client_id": {oauthClientID}, "redirect_uri": {local.redirect},
		"code_verifier": {verifier}, "resource": {as.resource},
	})
	if err != nil {
		v.page <- notCompleted(http.StatusOK, p.secrets.scrub(clean(err.Error())), local.retry)
		return err
	}
	// The page comes after the credential is stored, so what it says is true.
	v.page <- signedInPage(who)
	p.signedIn(target, who, placed)
	return nil
}

// complete checks what the browser came back with, exchanges the code for tokens and stores them.
func (p Program) complete(ctx context.Context, target loginTarget, as authServer, query, exchange url.Values) (
	*identity, placement, error,
) {
	code := query.Get("code")
	p.secrets.hide(code)
	switch {
	case query.Get("iss") != as.issuer:
		return nil, placement{}, &failure{status: exitFailed, message: "the answer in the browser does not come from " +
			"the authorization server of " + target.to.base + ": sign-in stopped"}
	case query.Get("error") == "access_denied":
		return nil, placement{}, &failure{status: exitCredential, message: "the sign-in was denied"}
	case query.Get("error") != "" || code == "":
		return nil, placement{}, &failure{status: exitFailed, message: fmt.Sprintf("the server refused the sign-in: %s",
			cut(oneLine(query.Get("error")+" "+query.Get("error_description")), maxCause))}
	}
	exchange.Set("code", code)
	answer := p.requestTokens(ctx, target.to, as.token, exchange)
	if answer.outcome != granted {
		status := exitFailed
		if answer.outcome == unsent || answer.outcome == lost {
			status = exitUnavailable
		}
		return nil, placement{}, &failure{status: status, message: "the sign-in was not completed: " + answer.why}
	}
	// A session that will not be stored is ended.
	abandon := func(cause error) error {
		if p.revoke(ctx, target.to, entry{}, answer.tokens, nil) {
			return cause
		}
		return leftOpen(cause)
	}
	who, err := p.identifySession(ctx, target, answer.tokens.Access)
	if err != nil {
		return nil, placement{}, abandon(err)
	}
	placed, err := target.files.put(ctx, target.to.base, kindOAuth, answer.tokens, target.insecure, p.retire(ctx, target))
	if err != nil {
		// Where the keyring may still give these tokens to a later command, they must go on working: that command
		// would send a revoked one, which ends every session of the user.
		if placed.mayHold {
			return nil, placement{}, leftOpen(err)
		}
		return nil, placement{}, abandon(err)
	}
	return who, placed, nil
}

// leftOpen is the failure of a login whose new session was not ended.
func leftOpen(cause error) error {
	return fmt.Errorf("%w\n  The new session %s", cause, stillOpen)
}

// identifySession asks who the new session belongs to. Only a server that refuses it fails: any other failure is a
// warning, so that the session the server has given is not lost.
func (p Program) identifySession(ctx context.Context, target loginTarget, token string) (*identity, error) {
	to := target.to
	to.credential = credential{token: token, source: sourceBrowser}
	who, err := identify(ctx, to)
	if err == nil {
		return who, nil
	}
	if f, ok := errors.AsType[*failure](err); ok && (f.status == exitCredential || f.status == exitForbidden) {
		return nil, err
	}
	target.notices.notice(fmt.Sprintf("Warning: could not read who you are: %v", err))
	return nil, nil
}

func signedInPage(who *identity) answerPage {
	text := "ctxflow CLI can now use the API."
	if who != nil && who.User != nil {
		text = fmt.Sprintf("ctxflow CLI can now use the API as %s in %s.", who.User.Name, who.Organization.Name)
	}
	return answerPage{
		status: http.StatusOK, Title: "You are signed in",
		Text: clean(text) + " You can close this tab and go back to the terminal.",
		Note: "To end this access later, run ctxflow logout or revoke it in Connected apps.",
	}
}
