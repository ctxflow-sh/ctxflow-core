// Package oidcdiscovery reads the OpenID Connect discovery document of an issuer that a user named. Every connection
// goes through package egress.
package oidcdiscovery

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

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/egress"
)

const (
	// wellKnownPath is where the document is, under the issuer.
	wellKnownPath = "/.well-known/openid-configuration"
	timeout       = 10 * time.Second
	maxBytes      = 1 << 20
)

// ErrIssuer is the failure for a text that is not an issuer URL.
var ErrIssuer = errors.New("not an issuer URL")

// ParseIssuer is raw without surrounding spaces and trailing slashes. It must be an absolute https URL (http too with
// allowHTTP) with a host and no credentials, query or fragment.
func ParseIssuer(raw string, allowHTTP bool) (string, error) {
	issuer := trimSlash(strings.TrimSpace(raw))
	u, ok := parseWebURL(issuer, allowHTTP)
	if !ok || u.User != nil || strings.ContainsAny(issuer, "?#") {
		return "", ErrIssuer
	}
	return issuer, nil
}

// parseWebURL reads an absolute https URL with a host (http too with allowHTTP).
func parseWebURL(raw string, allowHTTP bool) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && (!allowHTTP || u.Scheme != "http")) {
		return nil, false
	}
	return u, true
}

func trimSlash(issuer string) string { return strings.TrimRight(issuer, "/") }

// Metadata is the part of a discovery document that a sign-in needs.
type Metadata struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

// check refuses a document of another issuer or one whose endpoints are not all https URLs (http too with allowHTTP).
func (m Metadata) check(issuer string, allowHTTP bool) error {
	if trimSlash(m.Issuer) != trimSlash(issuer) {
		return errors.New("the document names another issuer")
	}
	for _, endpoint := range []string{m.AuthorizationEndpoint, m.TokenEndpoint, m.JWKSURI} {
		if _, ok := parseWebURL(endpoint, allowHTTP); !ok {
			return errors.New("the document lacks an https endpoint")
		}
	}
	return nil
}

// Fetch reads the document of issuer, which ParseIssuer accepted, and checks that it is the document of that issuer.
// With allowPrivate the issuer may be on a private or loopback address; with allowHTTP its endpoints may be http URLs.
func Fetch(ctx context.Context, issuer string, allowPrivate, allowHTTP bool) (Metadata, error) {
	allow := egress.PublicEndpointAddr
	if allowPrivate {
		allow = egress.PublicOrPrivateAddr
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, trimSlash(issuer)+wellKnownPath, nil)
	if err != nil {
		return Metadata{}, fmt.Errorf("build the discovery request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	res, err := egress.Client(allow).Do(req)
	if err != nil {
		return Metadata{}, fmt.Errorf("read the discovery document: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return Metadata{}, fmt.Errorf("read the discovery document: status %d", res.StatusCode)
	}
	var document Metadata
	if err := json.NewDecoder(io.LimitReader(res.Body, maxBytes)).Decode(&document); err != nil {
		return Metadata{}, fmt.Errorf("decode the discovery document: %w", err)
	}
	return document, document.check(issuer, allowHTTP)
}
