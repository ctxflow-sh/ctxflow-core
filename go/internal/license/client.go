package license

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf16"
)

// callTimeout is the longest a call to the license server may take: far below the lease on those calls (2 minutes),
// so a slow server ends as unreachable.
const callTimeout = 15 * time.Second

// maxResponseBytes caps what is read from the license server.
const maxResponseBytes = 1 << 20

// callFields is what the license server needs to know about this deployment, besides the credential.
type callFields struct {
	InstanceID string `json:"instance_id"`
	Domain     string `json:"domain"`
	Version    string `json:"version"`
}

// activateRequest is the body of POST /v1/activate: a license key or the token of an activation link.
type activateRequest struct {
	Key             string `json:"key,omitempty"`
	ActivationToken string `json:"activation_token,omitempty"`
	callFields
}

// renewRequest is the body of POST /v1/renew.
type renewRequest struct {
	RenewalToken string `json:"renewal_token"`
	callFields
}

// grant is the answer of activate and renew: the cert (raw JSON text) and the next renewal token.
type grant struct {
	cert         string
	renewalToken string
	// skewSeconds is the server time minus the local clock, in seconds; nil when the server did not send it.
	skewSeconds *int32
}

// serverCall is the outcome of a call to the license server.
type serverCall struct {
	grant  grant
	reason Reason // empty on success
}

// orgCertCall is the outcome of a call for an org cert.
type orgCertCall struct {
	cert   string
	reason Reason // empty on success
}

// client calls the license server.
type client struct {
	baseURL string
	http    *http.Client
	log     *slog.Logger
	now     func() time.Time
}

// newClient returns a client of the license server at serverURL. With an empty serverURL there is no default server:
// every call ends as unreachable without a request, and only an offline cert can license the instance.
func newClient(serverURL string, log *slog.Logger) *client {
	return &client{
		baseURL: strings.TrimRight(strings.TrimSpace(serverURL), "/"),
		http: &http.Client{
			Timeout:       callTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("the license server redirected") },
		},
		log: log,
		now: time.Now,
	}
}

// instanceFailure is why a key, token or renewal call failed, from its HTTP status; empty for a success status.
func instanceFailure(status int) Reason {
	switch {
	case status == http.StatusUnauthorized:
		return Unauthorized
	case status == http.StatusConflict:
		return MaxInstances
	case status == http.StatusGone:
		return LicenseCancelled
	case status >= 200 && status < 300:
		return ""
	}
	return Unreachable
}

// orgCertFailure is why a call for an org cert failed: 404 means the org has no license; 409 and 410 do not apply.
func orgCertFailure(status int) Reason {
	switch {
	case status == http.StatusUnauthorized:
		return Unauthorized
	case status == http.StatusNotFound:
		return NotFound
	case status >= 200 && status < 300:
		return ""
	}
	return Unreachable
}

// logError is the text of err without the license server URL, which can hold credentials. A request error quotes
// the URL, and a parse error can quote parts of it, so neither is logged as is.
func logError(err error) string {
	var uerr *url.Error
	if !errors.As(err, &uerr) {
		return err.Error()
	}
	if uerr.Op == "parse" {
		return "the license server URL does not parse"
	}
	return uerr.Op + ": " + uerr.Err.Error()
}

// do sends the request and reads the answer; the reason is Unreachable when it cannot be done.
func (c *client) do(ctx context.Context, method, path string, body any) (int, []byte, bool) {
	if c.baseURL == "" {
		c.log.Warn("license.server_not_configured", "path", path)
		return 0, nil, false
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			c.log.Error("license.request_encode_failed", "path", path, "error", logError(err))
			return 0, nil, false
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		c.log.Error("license.server_unreachable", "path", path, "error", logError(err))
		return 0, nil, false
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.log.Error("license.server_unreachable", "path", path, "error", logError(err))
		return 0, nil, false
	}
	defer func() { _ = res.Body.Close() }() // the answer is read; nothing to report on close
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil && instanceFailure(res.StatusCode) == "" {
		return res.StatusCode, nil, false
	}
	return res.StatusCode, data, true
}

// post POSTs body (already cut to the closed field list of the contract) to the license server.
func (c *client) post(ctx context.Context, path string, body any) serverCall {
	status, data, ok := c.do(ctx, http.MethodPost, path, body)
	if !ok {
		return serverCall{reason: Unreachable}
	}
	if reason := instanceFailure(status); reason != "" {
		if reason == Unreachable {
			c.log.Warn("license.server_error", "path", path, "status", status)
		}
		return serverCall{reason: reason}
	}
	g, ok := parseGrant(data, c.now())
	if !ok {
		c.log.Warn("license.server_bad_response", "path", path)
		return serverCall{reason: BadGrant}
	}
	if g.skewSeconds != nil && abs(int64(*g.skewSeconds)) > ClockSkewWarningSeconds {
		c.log.Warn("license.clock_skew", "path", path, "skewSeconds", *g.skewSeconds)
	}
	return serverCall{grant: g}
}

// parseGrant reads the answer of activate and renew: cert and renewal_token non-empty strings, server_time optional
// and a non-negative integer.
func parseGrant(data []byte, now time.Time) (grant, bool) {
	var raw map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return grant{}, false
	}
	cert, okCert := raw["cert"].(string)
	token, okToken := raw["renewal_token"].(string)
	if !okCert || !okToken || cert == "" || token == "" {
		return grant{}, false
	}
	g := grant{cert: cert, renewalToken: token}
	if v, present := raw["server_time"]; present {
		n, ok := v.(json.Number)
		if !ok {
			return grant{}, false
		}
		f, err := n.Float64()
		if err != nil || !safeInteger(f) || f < 0 {
			return grant{}, false
		}
		skew := int64(f) - now.Unix()
		if skew > math.MaxInt32 || skew < math.MinInt32 {
			return grant{}, false
		}
		s := int32(skew)
		g.skewSeconds = &s
	}
	return g, true
}

// activate is POST {base}/v1/activate: a key or an activation token for this instance.
func (c *client) activate(ctx context.Context, req activateRequest) serverCall {
	return c.post(ctx, "/v1/activate", req)
}

// renew is POST {base}/v1/renew: the renewal token for a fresh cert and the next token.
func (c *client) renew(ctx context.Context, req renewRequest) serverCall {
	return c.post(ctx, "/v1/renew", req)
}

// orgCert is GET {base}/v1/org-cert: the current cert of one organization of this instance (raw JSON text).
func (c *client) orgCert(ctx context.Context, instanceID, orgID string) orgCertCall {
	query := url.Values{"instance_id": {instanceID}, "org_id": {orgID}}
	status, data, ok := c.do(ctx, http.MethodGet, "/v1/org-cert?"+query.Encode(), nil)
	if !ok {
		return orgCertCall{reason: Unreachable}
	}
	if reason := orgCertFailure(status); reason != "" {
		return orgCertCall{reason: reason}
	}
	var body struct {
		Cert *string `json:"cert"`
	}
	if err := json.Unmarshal(data, &body); err != nil || body.Cert == nil {
		return orgCertCall{reason: BadGrant}
	}
	cert := strings.TrimSpace(*body.Cert)
	if cert == "" || len(utf16.Encode([]rune(cert))) > MaxCertBodyChars {
		return orgCertCall{reason: BadGrant}
	}
	return orgCertCall{cert: cert}
}

// MaxCertBodyChars is the longest cert text a body may carry (64 Ki characters).
const MaxCertBodyChars = 65536
