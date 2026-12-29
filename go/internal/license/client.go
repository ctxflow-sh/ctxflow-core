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

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// callTimeout is the longest a call to the hub may take: far below the lease on those calls (2 minutes),
// so a slow hub ends as unreachable.
const callTimeout = 15 * time.Second

// maxResponseBytes caps what is read from the hub.
const maxResponseBytes = 1 << 20

// callFields is what the hub needs to know about this deployment, besides the credential.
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
	// skewSeconds is the hub time minus the local clock, in seconds; nil when the hub did not send it.
	skewSeconds *int32
}

// hubCall is the outcome of a call to the hub.
type hubCall struct {
	grant  grant
	reason Reason // empty on success
}

// orgCertCall is the outcome of a call for an org cert.
type orgCertCall struct {
	cert   string
	reason Reason // empty on success
}

// client calls the hub.
type client struct {
	baseURL string
	http    *http.Client
	log     *slog.Logger
	now     func() time.Time
}

// newClient returns a client of hub. Its log lines name the hub, without the user info.
func newClient(hub url.URL, log *slog.Logger) *client {
	return &client{
		baseURL: hub.String(),
		http: &http.Client{
			Timeout:       callTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("the ctxflow hub redirected") },
		},
		log: log.With("hub", withoutUserinfo(hub)),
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

// logError is the text of err without the URL of the request, which can hold credentials: a request error quotes it.
func logError(err error) string {
	var uerr *url.Error
	if !errors.As(err, &uerr) {
		return err.Error()
	}
	return uerr.Op + ": " + uerr.Err.Error()
}

// do sends the request and reads the answer; the reason is Unreachable when it cannot be done.
func (c *client) do(ctx context.Context, method, path string, body any) (int, []byte, bool) {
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
		c.log.Error("license.hub_unreachable", "path", path, "error", logError(err))
		return 0, nil, false
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.log.Error("license.hub_unreachable", "path", path, "error", logError(err))
		return 0, nil, false
	}
	defer func() { _ = res.Body.Close() }() // the answer is read; nothing to report on close
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil && instanceFailure(res.StatusCode) == "" {
		return res.StatusCode, nil, false
	}
	return res.StatusCode, data, true
}

// logHubError logs the status of an answer that is an error of the hub, not one of the refusals of the contract.
func (c *client) logHubError(reason Reason, path string, status int) {
	if reason == Unreachable {
		c.log.Warn("license.hub_error", "path", path, "status", status)
	}
}

// post POSTs body (already cut to the closed field list of the contract) to the hub.
func (c *client) post(ctx context.Context, path string, body any) hubCall {
	status, data, ok := c.do(ctx, http.MethodPost, path, body)
	if !ok {
		return hubCall{reason: Unreachable}
	}
	if reason := instanceFailure(status); reason != "" {
		c.logHubError(reason, path, status)
		return hubCall{reason: reason}
	}
	g, ok := parseGrant(data, c.now())
	if !ok {
		c.log.Warn("license.hub_bad_response", "path", path)
		return hubCall{reason: BadGrant}
	}
	if g.skewSeconds != nil && abs(int64(*g.skewSeconds)) > ClockSkewWarningSeconds {
		c.log.Warn("license.clock_skew", "path", path, "skewSeconds", *g.skewSeconds)
	}
	return hubCall{grant: g}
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
func (c *client) activate(ctx context.Context, req activateRequest) hubCall {
	return c.post(ctx, "/v1/activate", req)
}

// renew is POST {base}/v1/renew: the renewal token for a fresh cert and the next token.
func (c *client) renew(ctx context.Context, req renewRequest) hubCall {
	return c.post(ctx, "/v1/renew", req)
}

// orgCert is GET {base}/v1/org-cert: the current cert of one organization of this instance (raw JSON text).
func (c *client) orgCert(ctx context.Context, instanceID, orgID string) orgCertCall {
	query := url.Values{"instance_id": {instanceID}, "org_id": {orgID}}
	const path = "/v1/org-cert"
	status, data, ok := c.do(ctx, http.MethodGet, path+"?"+query.Encode(), nil)
	if !ok {
		return orgCertCall{reason: Unreachable}
	}
	if reason := orgCertFailure(status); reason != "" {
		c.logHubError(reason, path, status)
		return orgCertCall{reason: reason}
	}
	var body struct {
		Cert *string `json:"cert"`
	}
	if err := json.Unmarshal(data, &body); err != nil || body.Cert == nil {
		return orgCertCall{reason: BadGrant}
	}
	cert := strings.TrimSpace(*body.Cert)
	if cert == "" || wire.UTF16Len(cert) > MaxCertBodyChars {
		return orgCertCall{reason: BadGrant}
	}
	return orgCertCall{cert: cert}
}

// MaxCertBodyChars is the longest cert text a body may carry (64 Ki characters).
const MaxCertBodyChars = 65536
