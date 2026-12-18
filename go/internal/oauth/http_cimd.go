package oauth

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const fetchTimeout = 5 * time.Second

// NewFetcher returns the Fetcher that reads a client metadata document safely: https only, GET, a five second
// limit, no redirect, at most CIMDMaxBytes of JSON, and a connection to an address that was resolved once and checked
// to be public (never a private, loopback or link-local address), so a name that changes its answer between the check
// and the connection cannot reach the local network.
func NewFetcher() Fetcher {
	return func(ctx context.Context, rawURL string) ([]byte, time.Duration, error) {
		u, ok := CIMDClientURL(rawURL)
		if !ok {
			return nil, 0, errors.New("not a valid metadata document address")
		}
		ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
		defer cancel()
		addr, err := publicAddress(ctx, u)
		if err != nil {
			return nil, 0, err
		}
		res, err := pinnedGet(ctx, u, addr)
		if err != nil {
			return nil, 0, err
		}
		defer func() { _ = res.Body.Close() }()
		body, err := documentBody(res)
		return body, MaxAge(res.Header.Get("Cache-Control"), CIMDDefaultTTL), err
	}
}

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
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}
	return res, nil
}

// documentBody reads the body of a response that must be a 200 JSON document of at most CIMDMaxBytes.
func documentBody(res *http.Response) ([]byte, error) {
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the metadata document answered %d", res.StatusCode)
	}
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if media != "application/json" && !strings.HasSuffix(media, "+json") {
		return nil, errors.New("the metadata document is not JSON")
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, CIMDMaxBytes+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("read: %w", err)
	case len(body) > CIMDMaxBytes:
		return nil, errors.New("the metadata document is too large")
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
