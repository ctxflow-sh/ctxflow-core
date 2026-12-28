package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

// socialProfile is what a provider says about the person who signed in.
type socialProfile struct {
	ID, Email, Name, Image string
	EmailVerified          bool
	Scope                  string
}

// socialProvider is the OAuth client of one provider.
type socialProvider struct {
	id      string
	oauth   *oauth2.Config
	profile func(ctx context.Context, client *http.Client) (socialProfile, error)
}

const (
	providerGoogle = "google"
	providerGitHub = "github"

	socialTimeout = 15 * time.Second
	socialMaxBody = 1 << 20
)

const googleUserInfoURL = "https://openidconnect.googleapis.com/v1/userinfo"

// The authorization and exchange addresses of the providers.
var (
	googleEndpoint = [2]string{"https://accounts.google.com/o/oauth2/v2/auth", "https://oauth2.googleapis.com/token"}
	githubEndpoint = [2]string{"https://github.com/login/oauth/authorize", "https://github.com/login/oauth/access_token"}
)

func endpoint(e [2]string) oauth2.Endpoint { return oauth2.Endpoint{AuthURL: e[0], TokenURL: e[1]} }

// newSocialProvider returns the client of a provider, or false for a provider that is not supported.
func newSocialProvider(id string, c OAuthCredentials, redirectURL string) (socialProvider, bool) {
	base := oauth2.Config{ClientID: c.ClientID, ClientSecret: c.ClientSecret, RedirectURL: redirectURL}
	switch id {
	case providerGoogle:
		addresses, userInfo := googleAddresses()
		base.Endpoint = endpoint(addresses)
		base.Scopes = []string{"email", "profile", "openid"}
		return socialProvider{id: id, oauth: &base, profile: googleProfile(userInfo)}, true
	case providerGitHub:
		base.Endpoint = endpoint(githubEndpoint)
		base.Scopes = []string{"read:user", "user:email"}
		return socialProvider{id: id, oauth: &base, profile: githubProfile}, true
	}
	return socialProvider{}, false
}

// exchange trades an authorization code for tokens and reads the profile of the person.
func (p socialProvider) exchange(ctx context.Context, code, verifier string) (*oauth2.Token, socialProfile, error) {
	ctx, cancel := context.WithTimeout(ctx, socialTimeout)
	defer cancel()
	tok, err := p.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, socialProfile{}, fmt.Errorf("exchange code: %w", err)
	}
	prof, err := p.profile(ctx, p.oauth.Client(ctx, tok))
	if err != nil {
		return nil, socialProfile{}, err
	}
	prof.Scope = strings.Join(p.oauth.Scopes, ",")
	return tok, prof, nil
}

// getJSON reads a JSON document from a provider API.
func getJSON(ctx context.Context, client *http.Client, url string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ctxflow")
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("get %s: %w", url, err)
	}
	defer func() { _ = res.Body.Close() }() // the body is read to its end below; nothing to report
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("get %s: status %d", url, res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, socialMaxBody))
	if err != nil {
		return fmt.Errorf("read %s: %w", url, err)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode %s: %w", url, err)
	}
	return nil
}

// googleProfile reads the profile of a person from the userinfo address of Google.
func googleProfile(userInfoURL string) func(context.Context, *http.Client) (socialProfile, error) {
	return func(ctx context.Context, client *http.Client) (socialProfile, error) {
		return readGoogleProfile(ctx, client, userInfoURL)
	}
}

func readGoogleProfile(ctx context.Context, client *http.Client, userInfoURL string) (socialProfile, error) {
	var u struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := getJSON(ctx, client, userInfoURL, &u); err != nil {
		return socialProfile{}, err
	}
	return socialProfile{ID: u.Sub, Email: u.Email, EmailVerified: u.EmailVerified, Name: u.Name, Image: u.Picture}, nil
}

func githubProfile(ctx context.Context, client *http.Client) (socialProfile, error) {
	var u struct {
		ID        int64  `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		AvatarURL string `json:"avatar_url"`
		Email     string `json:"email"`
	}
	if err := getJSON(ctx, client, "https://api.github.com/user", &u); err != nil {
		return socialProfile{}, err
	}
	p := socialProfile{ID: strconv.FormatInt(u.ID, 10), Name: u.Name, Image: u.AvatarURL, Email: u.Email}
	if p.Name == "" {
		p.Name = u.Login
	}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := getJSON(ctx, client, "https://api.github.com/user/emails", &emails); err != nil {
		return socialProfile{}, err
	}
	for _, e := range emails {
		if e.Primary {
			p.Email, p.EmailVerified = e.Email, e.Verified
		}
	}
	return p, nil
}
