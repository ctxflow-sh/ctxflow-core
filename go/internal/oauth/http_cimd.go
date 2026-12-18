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
		port := u.Port()
		if port == "" {
			port = "443"
		}
		pinned := net.JoinHostPort(addr.String(), port)
		client := &http.Client{
			Timeout: fetchTimeout,
			Transport: &http.Transport{
				Proxy: nil,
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
			return nil, 0, err
		}
		req.Header.Set("Accept", "application/json")
		res, err := client.Do(req)
		if err != nil {
			return nil, 0, fmt.Errorf("fetch: %w", err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, 0, fmt.Errorf("the metadata document answered %d", res.StatusCode)
		}
		media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
		if media != "application/json" && !strings.HasSuffix(media, "+json") {
			return nil, 0, errors.New("the metadata document is not JSON")
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, CIMDMaxBytes+1))
		if err != nil {
			return nil, 0, fmt.Errorf("read: %w", err)
		}
		if len(body) > CIMDMaxBytes {
			return nil, 0, errors.New("the metadata document is too large")
		}
		return body, MaxAge(res.Header.Get("Cache-Control"), CIMDDefaultTTL), nil
	}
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
