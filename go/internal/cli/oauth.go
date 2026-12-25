package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The browser login: the CLI is the built-in public client of the authorization server of ctxflow, and its tokens are
// for the API.
const (
	oauthClientID = "ctxflow-cli"
	scopeAPI      = "api"
	scopeOffline  = "offline_access"

	resourcePath           = "/api/v1"
	resourceMetadataPath   = "/.well-known/oauth-protected-resource" + resourcePath
	authServerMetadataPath = "/.well-known/oauth-authorization-server"

	// oauthWait is the longest a request of OAuth may take. It is short, so that a renewal with no answer can be sent
	// again while the server still repeats its answer.
	oauthWait = 10 * time.Second
	maxOAuth  = 64 << 10

	// renewBefore is the life an access token needs to be sent as it is.
	renewBefore = time.Minute
	// noteWindow is how long after a renewal started it may be sent again. The server repeats its answer for 30 s;
	// later, a spent refresh token ends every session of the user.
	noteWindow = 25 * time.Second
)

// authServer is what the discovery documents of a server say.
type authServer struct {
	issuer, authorize, token, revoke string
	// resource is the API as the server names it: the audience of the tokens.
	resource string
}

// oauthLimit is the longest a request of OAuth may take: --timeout only makes it shorter.
func (s server) oauthLimit() time.Duration {
	if s.timeout > 0 {
		return min(s.timeout, oauthWait)
	}
	return oauthWait
}

// oauthRequest sends one request of OAuth, a form when there is one. No redirect is followed.
func (s server) oauthRequest(ctx context.Context, method, address string, form url.Values) (response, *progress, error) {
	ctx, cancel := context.WithTimeout(ctx, s.oauthLimit())
	defer cancel()
	reached := &progress{}
	var body io.Reader = http.NoBody
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(reached.trace(ctx), method, address, body)
	if err != nil {
		return response{}, reached, fmt.Errorf("build the request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", s.userAgent)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := s.do(req, maxOAuth)
	return res, reached, err
}

// discover reads the discovery documents of the server. The authorization server and its endpoints must be on the
// origin of the server, so that no code or token goes anywhere else.
func discover(ctx context.Context, to server) (authServer, error) {
	var resource struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
	}
	if err := to.document(ctx, to.base+resourceMetadataPath, &resource); err != nil {
		return authServer{}, err
	}
	if err := to.checkResource(resource.Resource); err != nil {
		return authServer{}, err
	}
	if len(resource.AuthorizationServers) == 0 {
		return authServer{}, to.noBrowserLogin()
	}
	issuer := resource.AuthorizationServers[0]
	if err := sameOrigin(to.base, issuer); err != nil {
		return authServer{}, err
	}
	parsed, err := url.Parse(issuer)
	if err != nil {
		return authServer{}, to.noBrowserLogin()
	}
	var metadata struct {
		Issuer        string `json:"issuer"`
		Authorization string `json:"authorization_endpoint"`
		Token         string `json:"token_endpoint"`
		Revocation    string `json:"revocation_endpoint"`
	}
	address := parsed.Scheme + "://" + parsed.Host + authServerMetadataPath + parsed.EscapedPath()
	if err := to.document(ctx, address, &metadata); err != nil {
		return authServer{}, err
	}
	if metadata.Issuer != issuer {
		return authServer{}, &failure{status: exitFailed, message: fmt.Sprintf(
			"the discovery documents of %s name two authorization servers", to.base)}
	}
	for _, endpoint := range []string{metadata.Authorization, metadata.Token, metadata.Revocation} {
		if err := sameOrigin(to.base, endpoint); err != nil {
			return authServer{}, err
		}
	}
	return authServer{
		issuer: issuer, authorize: metadata.Authorization, token: metadata.Token, revoke: metadata.Revocation,
		resource: resource.Resource,
	}, nil
}

// document reads a discovery document into out.
func (s server) document(ctx context.Context, address string, out any) error {
	res, reached, err := s.oauthRequest(ctx, http.MethodGet, address, nil)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return &failure{status: exitUnavailable, message: fmt.Sprintf(
			"no answer from %s in %s, the longest a request of the browser login may take", s.base, s.oauthLimit())}
	case err != nil:
		return unanswered(s, call{method: http.MethodGet}, reached, err)
	case res.status >= 300 && res.status < 400:
		return refusal(s, call{method: http.MethodGet}, res)
	case res.status == http.StatusTooManyRequests:
		return &failure{status: exitLimited, message: fmt.Sprintf("%s: too many requests (HTTP %d)", s.base, res.status)}
	case res.status >= http.StatusInternalServerError:
		return &failure{status: exitUnavailable, message: fmt.Sprintf("%s is not available (HTTP %d)", s.base, res.status)}
	case res.status == http.StatusNotFound || !json.Valid(res.body):
		return s.noBrowserLogin()
	case res.status != http.StatusOK || json.Unmarshal(res.body, out) != nil:
		return &failure{status: exitFailed, message: fmt.Sprintf(
			"%s does not give its discovery documents (HTTP %d)", s.base, res.status)}
	}
	return nil
}

func (s server) noBrowserLogin() *failure {
	return &failure{status: exitFailed, message: fmt.Sprintf(
		"%s does not offer browser login: it is an older version, or OAuth is off.\n"+
			"  Create a personal token in the web app and run: %s < token.txt", s.base, s.login("--"+flagWithToken))}
}

// checkResource checks that the server names itself as the user does: a token is valid only for the name the server
// gives to its API.
func (s server) checkResource(resource string) error {
	base := s.base
	named, found := strings.CutSuffix(resource, resourcePath)
	if !found {
		return s.noBrowserLogin()
	}
	other, err := parseBaseURL(named)
	switch {
	case err != nil:
		return &failure{status: exitUsage, message: fmt.Sprintf("%s calls itself %q, which cannot be used to sign in", base, named)}
	case other != base:
		return &failure{status: exitUsage, message: fmt.Sprintf(
			"the server at %s is configured as %s: run the command with --%s %s", base, other, flagAPIURL, other)}
	}
	return nil
}

// sameOrigin refuses an address that is not on the origin of the server.
func sameOrigin(base, address string) error {
	b, errBase := url.Parse(base)
	a, err := url.Parse(address)
	if errBase != nil || err != nil || a.User != nil || a.Scheme != b.Scheme || host(a) != host(b) {
		return &failure{status: exitFailed, message: fmt.Sprintf(
			"the discovery documents of %s point to %q, which is not on that server: refusing to sign in there", base, address)}
	}
	return nil
}

// outcome is what a request for tokens ended with.
type outcome int

const (
	// granted gives tokens.
	granted outcome = iota
	// unsent never left, and unprocessed was turned away, with a 429, before the server did anything with it: these two
	// leave the token surely unspent, as declined does.
	unsent
	unprocessed
	// lost may have been processed with no answer that says so: the token it carried may be spent.
	lost
	// invalidGrant is a code or a refresh token that the server no longer takes. declined is another error of OAuth,
	// which the server decides before it spends anything, and rejected any other refusal, which says nothing about that.
	invalidGrant
	declined
	rejected
)

// grant is the answer of the token endpoint.
type grant struct {
	outcome outcome
	tokens  secret
	// status is the HTTP status, zero with no answer; why says what went wrong, never with the answer itself.
	status int
	why    string
}

// requestTokens sends form to the token endpoint. The secrets of a success are hidden from the error output.
func (p Program) requestTokens(ctx context.Context, to server, endpoint string, form url.Values) grant {
	res, reached, err := to.oauthRequest(ctx, http.MethodPost, endpoint, form)
	if err != nil {
		if !reached.connected.Load() {
			return grant{outcome: unsent, why: "cannot reach the server: " + err.Error()}
		}
		return grant{outcome: lost, why: "no complete answer: " + err.Error()}
	}
	var body struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Error        string `json:"error"`
	}
	decodeErr := json.Unmarshal(res.body, &body)
	out := grant{outcome: rejected, status: res.status, why: fmt.Sprintf("the server answered HTTP %d", res.status)}
	if body.Error != "" {
		out.why += " (" + cut(oneLine(body.Error), maxCause) + ")"
	}
	switch {
	case res.status == http.StatusOK:
		if decodeErr != nil || body.AccessToken == "" || body.RefreshToken == "" || body.ExpiresIn <= 0 {
			out.outcome, out.why = lost, "the answer of the server holds no tokens"
			return out
		}
		out.outcome = granted
		out.tokens = secret{
			Access: body.AccessToken, Refresh: body.RefreshToken,
			Expiry: time.Now().Add(time.Duration(body.ExpiresIn) * time.Second).UTC(),
		}
		p.hideSecret(out.tokens)
	case res.status == http.StatusTooManyRequests:
		out.outcome = unprocessed
	case res.status >= http.StatusInternalServerError:
		out.outcome = lost
	case body.Error == "invalid_grant":
		out.outcome = invalidGrant
	case decodeErr == nil && body.Error != "" &&
		(res.status == http.StatusBadRequest || res.status == http.StatusUnauthorized):
		out.outcome = declined
	}
	return out
}

func refreshForm(as authServer, refreshToken string) url.Values {
	return url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}, "client_id": {oauthClientID},
		"resource": {as.resource},
	}
}

// sendNoted sends the refresh token of a renewal noted at since, which may have spent it already: only while the server
// still repeats its answer, and with a request that ends by then. sent is false when it is too late to send it.
func (p Program) sendNoted(ctx context.Context, to server, as authServer, refreshToken string, since time.Time) (
	answer grant, sent bool,
) {
	if !inWindow(since) {
		return grant{}, false
	}
	ctx, cancel := context.WithDeadline(ctx, since.Add(noteWindow))
	defer cancel()
	return p.requestTokens(ctx, to, as.token, refreshForm(as, refreshToken)), true
}

// revoke ends the session of a stored browser login on the server, under the lock, and reports whether it did. mark is
// called, when it is not nil, before the token is revoked; an error of it stops the revocation.
func (p Program) revoke(ctx context.Context, to server, stored entry, kept secret, mark func() error) bool {
	p.hideSecret(kept)
	// A token that an interrupted renewal may have spent is never sent again after the window.
	if stored.RenewingSince != nil && !inWindow(*stored.RenewingSince) {
		return false
	}
	as, err := discover(ctx, to)
	if err != nil {
		return false
	}
	token := kept.Refresh
	if stored.RenewingSince != nil {
		renewed, sent := p.sendNoted(ctx, to, as, token, *stored.RenewingSince)
		if !sent || renewed.outcome != granted {
			return renewed.outcome == invalidGrant
		}
		token = renewed.tokens.Refresh
	}
	if mark != nil && mark() != nil {
		return false
	}
	res, _, err := to.oauthRequest(ctx, http.MethodPost, as.revoke, url.Values{
		"token": {token}, "token_type_hint": {"refresh_token"}, "client_id": {oauthClientID},
	})
	if err != nil {
		return false
	}
	// A token the server does not have any more is refused with invalid_request: there is no session to end.
	var body struct {
		Error string `json:"error"`
	}
	return res.status == http.StatusOK ||
		res.status == http.StatusBadRequest && json.Unmarshal(res.body, &body) == nil && body.Error == "invalid_request"
}

// inWindow is true while a renewal noted at since may be sent again. A note from the future says that the clock moved,
// and then its age is not known.
func inWindow(since time.Time) bool {
	age := time.Since(since)
	return age >= -time.Second && age <= noteWindow
}

// session is the stored browser login of a command, renewed while it runs.
type session struct {
	program Program
	files   store
	// via is the server the session is of, and how to reach it.
	via  server
	kept secret
	// interrupted is set when a renewal was not ended when the session was read.
	interrupted bool
}

// token is the access token to send, renewed first when it has little life left.
func (s *session) token(ctx context.Context) (string, error) {
	if !s.interrupted && time.Until(s.kept.Expiry) > renewBefore {
		return s.kept.Access, nil
	}
	return s.renew(ctx, "")
}

// renew gets an access token other than stale. Under the lock the store is read again: another command may have renewed
// the session already, and then its token is used.
func (s *session) renew(ctx context.Context, stale string) (string, error) {
	base := s.via.base
	var token string
	err := s.files.locked(ctx, func() error {
		file, err := s.files.load()
		if err != nil {
			return err
		}
		stored, found := file.Servers[base]
		switch {
		case !found:
			return &failure{status: exitCredential, message: fmt.Sprintf("you signed out of %s while this command ran", base)}
		case stored.Storage == "":
			return sessionEnded(base, s.via.login())
		}
		kept, err := s.files.read(base, stored)
		if err != nil {
			return &failure{status: exitCredential, message: fmt.Sprintf(
				"cannot use the session of %s: %v\n  Run \"%s\" again.", base, err, s.via.login())}
		}
		s.program.hideSecret(kept)
		renewedElsewhere := stored.Kind != kindOAuth ||
			stored.RenewingSince == nil && kept.Access != stale && time.Until(kept.Expiry) > renewBefore
		if !renewedElsewhere {
			if kept, err = s.refresh(ctx, file, stored, kept); err != nil {
				return err
			}
		}
		s.kept, s.interrupted, token = kept, false, kept.bearer()
		return nil
	})
	return token, err
}

// refresh trades the refresh token for new tokens and stores them. A note in the file says that a renewal is under way
// from before the request until its answer is stored, so that a token that may be spent is not sent too late.
func (s *session) refresh(ctx context.Context, file saved, stored entry, kept secret) (secret, error) {
	found := stored.RenewingSince != nil
	if found && !inWindow(*stored.RenewingSince) {
		return secret{}, s.giveUp(file, stored)
	}
	as, err := discover(ctx, s.via)
	if err != nil {
		return secret{}, err
	}
	if !found {
		now := time.Now().UTC()
		stored.RenewingSince = &now
		if err := s.note(file, stored); err != nil {
			return secret{}, err
		}
	}
	// The clock is looked at again: the discovery documents may have taken long.
	answer, spent, sent := s.ask(ctx, as, kept, *stored.RenewingSince)
	if !sent {
		return secret{}, s.giveUp(file, stored)
	}
	switch answer.outcome {
	case granted:
		s.store(file, stored, answer.tokens)
		return answer.tokens, nil
	case invalidGrant:
		if err := s.end(file, stored); err != nil {
			return secret{}, err
		}
		return secret{}, sessionEnded(s.via.base, s.via.login())
	case unsent, unprocessed, declined:
		// The note stays when an earlier request may have spent the token.
		if err := s.unnote(file, stored, found || spent); err != nil {
			return secret{}, err
		}
	case lost, rejected:
	}
	return secret{}, renewalFailure(s.via.base, answer)
}

// ask sends the renewal noted at since, and once again when no answer says what became of it. spent is set when a
// request with no answer may have been processed, and sent is false when it was too late to send any.
func (s *session) ask(ctx context.Context, as authServer, kept secret, since time.Time) (answer grant, spent, sent bool) {
	answer, sent = s.program.sendNoted(ctx, s.via, as, kept.Refresh, since)
	spent = answer.outcome == lost
	if sent && spent {
		if again, repeated := s.program.sendNoted(ctx, s.via, as, kept.Refresh, since); repeated {
			answer = again
		}
	}
	return answer, spent, sent
}

// giveUp ends a session whose renewal did not end, too long ago to be sent again.
func (s *session) giveUp(file saved, stored entry) error {
	if err := s.end(file, stored); err != nil {
		return err
	}
	ended := sessionEnded(s.via.base, s.via.login())
	ended.message = "The last renewal of your session did not finish, so it cannot go on.\n" + ended.message +
		"\nWarning: the session " + stillOpen
	return ended
}

// note writes the entry of the session, with or without the note of a renewal.
func (s *session) note(file saved, stored entry) error {
	file.Servers[s.via.base] = stored
	return s.files.write(file)
}

// unnote removes the note of a renewal that did not spend the refresh token, unless it has to stay.
func (s *session) unnote(file saved, stored entry, stays bool) error {
	if stays {
		return nil
	}
	stored.RenewingSince = nil
	return s.note(file, stored)
}

// renewalFailure is the failure of a renewal that keeps the session.
func renewalFailure(base string, answer grant) *failure {
	status, why := exitUnavailable, answer.why
	switch {
	case answer.status == http.StatusTooManyRequests:
		status = exitLimited
	case answer.outcome == declined || answer.outcome == rejected:
		status, why = exitCredential, "the renewal was refused: "+why
	}
	return &failure{status: status, message: fmt.Sprintf("cannot renew your session on %s: %s", base, why)}
}

// store keeps the tokens of a renewal. The server has given them, so a failure to keep them is a warning: this command
// goes on with them.
func (s *session) store(file saved, stored entry, tokens secret) {
	base := s.via.base
	notices := output{notices: s.via.notices}
	placed, _, err := s.files.keep(file, base, kindOAuth, tokens, stored.Storage == inFile)
	if err != nil {
		notices.notice(fmt.Sprintf("Warning: the renewed session was not stored: %v", err))
		return
	}
	if placed.refused != nil {
		notices.notice(unencrypted(s.files, placed.refused))
	}
	warnLeftovers(notices, base, placed)
}

// end removes the secret of a session that the server no longer takes, or may not take.
func (s *session) end(file saved, stored entry) error {
	base := s.via.base
	file.Servers[base] = entry{Kind: kindOAuth}
	if err := s.files.write(file); err != nil {
		return err
	}
	if stored.Storage == inKeyring {
		if err := keyringDelete(base); err != nil {
			output{notices: s.via.notices}.notice(leftoverWarning(base, err))
		}
	}
	return nil
}

// sessionEnded is the failure of a command whose browser login is over; login is the command that signs in again.
func sessionEnded(base, login string) *failure {
	return &failure{status: exitCredential, message: fmt.Sprintf("Your session on %s has ended. Run \"%s\".", base, login)}
}
