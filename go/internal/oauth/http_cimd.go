package oauth

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"time"
)

const fetchTimeout = 5 * time.Second

// fetchFailure is what a client sees when its document cannot be fetched, whatever the cause (a refused address, a
// network error): the text of @better-auth/cimd. It tells nothing about the local network.
const fetchFailure = "Failed to fetch metadata document (network error or redirect blocked)"

// NewFetcher returns the Fetcher that reads a client metadata document or a key set safely: https only, GET, a five second
// limit, no redirect, only JSON, at most CIMDMaxBytes (a document) or jwksMaxBytes (a key set), and a connection to an
// address that was resolved once and checked to be public (never a private, loopback or link-local address), so a name
// that changes its answer between the check and the connection cannot reach the local network. The wording of the
// errors is the one of @better-auth/cimd (documents) and @better-auth/oauth-provider (key sets).
func NewFetcher() Fetcher {
	return func(ctx context.Context, rawURL string, kind FetchKind) ([]byte, time.Duration, error) {
		u, err := fetchTarget(rawURL, kind)
		if err != nil {
			return nil, 0, err
		}
		ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
		defer cancel()
		addr, err := publicAddress(ctx, u)
		if err != nil {
			return nil, 0, fetchError(kind.failure())
		}
		res, err := pinnedGet(ctx, u, addr)
		if err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, 0, fetchError(kind.timeout())
			}
			return nil, 0, fetchError(kind.failure())
		}
		defer func() { _ = res.Body.Close() }()
		body, err := responseBody(res, kind)
		return body, MaxAge(res.Header.Get("Cache-Control"), CIMDDefaultTTL), err
	}
}

// fetchTarget checks the address to fetch: a client id for a document, an https address for a key set.
func fetchTarget(rawURL string, kind FetchKind) (*url.URL, error) {
	if kind == FetchDocument {
		return ValidateClientIDURL(rawURL)
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fetchError(kind.failure())
	}
	return u, nil
}

func (k FetchKind) failure() string {
	if k == FetchJWKS {
		return "failed to fetch client JWKS"
	}
	return fetchFailure
}

func (k FetchKind) timeout() string {
	if k == FetchJWKS {
		return "JWKS fetch timed out"
	}
	return fmt.Sprintf("Metadata document fetch timed out after %dms", fetchTimeout.Milliseconds())
}

// fetchError is a failure to read a metadata document, worded as @better-auth/cimd words it (the client sees it).
type fetchError string

func (e fetchError) Error() string { return string(e) }

// jsonContentType is JSON_CONTENT_TYPE_RE of @better-auth/cimd.
var jsonContentType = regexp.MustCompile(`(?i)^application/(?:[-\w.]+\+)?json\s*(?:;|$)`)

// pinnedGet sends the GET request to the address that was checked, with the name of the URL for TLS and no redirect.
func pinnedGet(ctx context.Context, u *url.URL, addr netip.Addr) (*http.Response, error) {
	port := u.Port()
	if port == "" {
		port = "443"
	}
	pinned := net.JoinHostPort(addr.String(), port)
	client := &http.Client{
		Timeout: fetchTimeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, pinned)
			},
			TLSClientConfig:   &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12},
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	return client.Do(req)
}

// responseBody reads the body of a response that must be a 200 JSON document of at most the limit of its kind.
func responseBody(res *http.Response, kind FetchKind) ([]byte, error) {
	if kind == FetchJWKS {
		return keysBody(res)
	}
	switch {
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return nil, fetchError("Metadata document fetch must not follow redirects")
	case res.StatusCode != http.StatusOK:
		return nil, fetchError(fmt.Sprintf("Metadata document fetch returned HTTP %d", res.StatusCode))
	}
	contentType := res.Header.Get("Content-Type")
	if !jsonContentType.MatchString(contentType) {
		if contentType == "" {
			contentType = "(none)"
		}
		return nil, fetchError(fmt.Sprintf("Metadata document must be JSON (got Content-Type %q)", contentType))
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, CIMDMaxBytes+1))
	switch {
	case err != nil:
		return nil, fetchError(fetchFailure)
	case len(body) > CIMDMaxBytes:
		return nil, fetchError(fmt.Sprintf("Metadata document exceeds %dKB size limit", CIMDMaxBytes/1024))
	}
	return body, nil
}

// keysBody is fetchJwksFromUri of @better-auth/oauth-provider: a 200 answer of a JSON media type, at most 64 KiB.
func keysBody(res *http.Response) ([]byte, error) {
	switch {
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return nil, fetchError("JWKS fetch redirected")
	case res.StatusCode != http.StatusOK:
		return nil, fetchError(fmt.Sprintf("JWKS fetch returned %d", res.StatusCode))
	case !jsonContentType.MatchString(res.Header.Get("Content-Type")):
		return nil, fetchError("JWKS response must use a JSON media type")
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, jwksMaxBytes+1))
	switch {
	case err != nil:
		return nil, fetchError("failed to fetch client JWKS")
	case len(body) > jwksMaxBytes:
		return nil, fetchError("JWKS response exceeds 64 KiB")
	}
	return body, nil
}

// publicAddress resolves the host once and returns an address, refusing the host when any answer is not public.
func publicAddress(ctx context.Context, u *url.URL) (netip.Addr, error) {
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		if !PublicAddr(ip) {
			return netip.Addr{}, errors.New("the host is not a public address")
		}
		return ip, nil
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addrs) == 0 {
		return netip.Addr{}, fmt.Errorf("the host does not resolve: %w", err)
	}
	for _, a := range addrs {
		if !PublicAddr(a) {
			return netip.Addr{}, errors.New("the host resolves to a non-public address")
		}
	}
	return addrs[0], nil
}
