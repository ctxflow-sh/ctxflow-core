package license

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/httpserver"
)

const licenseTag = "License"

// StatusBody is the license status of the instance (licenseStatusSchema).
type StatusBody struct {
	State         string   `json:"state" enum:"unlicensed,active,grace,expired"`
	InstanceID    string   `json:"instanceId"`
	Plan          *string  `json:"plan" nullable:"true"`
	Features      []string `json:"features" nullable:"false"`
	Exp           *int64   `json:"exp" nullable:"true" minimum:"0"`
	SubEnd        *int64   `json:"subEnd" nullable:"true" minimum:"0"`
	SubEndWarning bool     `json:"subEndWarning"`
	// LastRenewedAt is the epoch seconds of the last activation or renewal; null for a pasted cert.
	LastRenewedAt *int64 `json:"lastRenewedAt" nullable:"true" minimum:"0"`
	// ClockSkewSeconds is the license server time minus the local clock at the last grant; null before any grant.
	ClockSkewSeconds *int32 `json:"clockSkewSeconds" nullable:"true"`
	ClockSkewWarning bool   `json:"clockSkewWarning"`
	// KeyFromEnv is true when CTXFLOW_LICENSE_KEY is set: the key comes from the environment (the value is never sent).
	KeyFromEnv  bool    `json:"keyFromEnv"`
	PurchaseURL *string `json:"purchaseUrl" nullable:"true" doc:"Account page of the license server for this instance, to buy or manage a plan. GET /license adds the active organization (org_id); activate, cert and renew answer without it. Null before the instance has an id."`
}

// adminStatusBody is the full status an instance admin gets.
type adminStatusBody struct {
	StatusBody
	CanManage bool `json:"canManage" enum:"true"`
}

// reducedStatusBody is what every signed-in user sees: no instance id, clock skew value, key source or last renewal.
type reducedStatusBody struct {
	State            string   `json:"state" enum:"unlicensed,active,grace,expired"`
	Plan             *string  `json:"plan" nullable:"true"`
	Features         []string `json:"features" nullable:"false"`
	Exp              *int64   `json:"exp" nullable:"true" minimum:"0"`
	SubEnd           *int64   `json:"subEnd" nullable:"true" minimum:"0"`
	SubEndWarning    bool     `json:"subEndWarning"`
	ClockSkewWarning bool     `json:"clockSkewWarning"`
	CanManage        bool     `json:"canManage" enum:"false"`
}

func statusBodyOf(s Status, purchaseURL *string) StatusBody {
	return StatusBody{
		State: string(s.State), InstanceID: s.InstanceID, Plan: s.Plan, Features: s.Features, Exp: s.Exp, SubEnd: s.SubEnd,
		SubEndWarning: s.SubEndWarning, LastRenewedAt: s.LastRenewedAt, ClockSkewSeconds: s.ClockSkewSeconds,
		ClockSkewWarning: s.ClockSkewWarning, KeyFromEnv: s.KeyFromEnvironment, PurchaseURL: purchaseURL,
	}
}

func reducedStatusBodyOf(s Status) reducedStatusBody {
	return reducedStatusBody{
		State: string(s.State), Plan: s.Plan, Features: s.Features, Exp: s.Exp, SubEnd: s.SubEnd,
		SubEndWarning: s.SubEndWarning, ClockSkewWarning: s.ClockSkewWarning,
	}
}

type (
	statusResponse struct {
		// Body is the admin shape for an instance admin and the reduced one for everyone else.
		Body api.Either[adminStatusBody, reducedStatusBody]
	}
	statusOutput struct{ Body StatusBody }
	orgOutput    struct {
		Body struct {
			OrgID string `json:"orgId"`
		}
	}
)

type activateInput struct {
	Body struct {
		Key             *string `json:"key,omitempty" maxLength:"512"`
		ActivationToken *string `json:"activation_token,omitempty" maxLength:"2048"`
		// Replace confirms that the activation may replace the license the instance already holds.
		Replace *bool `json:"replace,omitempty"`
	}
}

type certInput struct {
	Body struct {
		Cert string `json:"cert" maxLength:"65536"`
	}
}

// licenseCallErrors are the refusals of an instance admin request that calls the license server or installs a cert.
var licenseCallErrors = []apierr.Code{
	apierr.Validation, apierr.LicenseRejected, apierr.LicenseConflict, apierr.LicenseCancelled, apierr.LicenseServerUnreachable,
}

// issue is the VALIDATION error of one field.
func issue(field, message string) error {
	return apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{field}, Message: message}})
}

// trimmed is the field as the contract reads it: trimmed, and not empty.
func trimmed(value *string) (string, bool) {
	if value == nil {
		return "", false
	}
	text := strings.TrimSpace(*value)
	return text, text != ""
}

// Register declares the operations of the license module on a.
func Register(a *api.API, svc *Service) {
	registerStatus(a, svc)
	registerInstanceCert(a, svc)
	registerRefresh(a, svc)
	registerOrgCertPush(a, svc)
}

func registerStatus(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "getLicenseStatus", Method: http.MethodGet, Path: "/license", Tags: []string{licenseTag},
		Summary: "License status of the instance",
		Description: "State, plan, features, `exp`, `sub_end`, the last renewal and the clock skew, plus `canManage` (whether the caller is an " +
			"instance admin). An admin also gets `purchaseUrl`, the account page of the license server for this instance and the active organization. Non-admins get the reduced shape. An admin looking at an instance that never stored a license creates its id.",
		Audience: api.AudienceInternal, Status: api.StatusDone,
	}, guard.SessionWithAdminOrganization(), func(ctx context.Context, s guard.SessionTenant, _ *struct{}) (*statusResponse, error) {
		u := s.User
		status, err := svc.LicenseStatus(ctx)
		if err != nil {
			return nil, err
		}
		if !auth.IsInstanceAdmin(svc.cfg.InstanceAdmins, u.Email, u.EmailVerified) {
			reduced := reducedStatusBodyOf(status)
			return &statusResponse{Body: api.Either[adminStatusBody, reducedStatusBody]{B: &reduced}}, nil
		}
		// An instance that never stored a license has no id yet: an admin looking at the page creates it.
		if status.InstanceID == "" {
			if status, err = svc.InitializeInstance(ctx); err != nil {
				return nil, err
			}
		}
		return &statusResponse{Body: api.Either[adminStatusBody, reducedStatusBody]{A: &adminStatusBody{StatusBody: statusBodyOf(status, svc.PurchaseURL(status.InstanceID, s.TenantID)), CanManage: true}}}, nil
	})
}

// registerInstanceCert declares the operations an instance admin uses to give the instance its cert.
func registerInstanceCert(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "activateLicense", Method: http.MethodPost, Path: "/license/activate", Tags: []string{licenseTag},
		Summary: "Activate the instance with a license key or an activation token",
		Description: "Instance admin only. Both go through the same call to the license server. 409 `replace_required` when the instance already " +
			"holds a license and `replace` is not `true`. 400 `invalid_credential`, 409 `max_instances`, 410 `license_cancelled`, 502 `unreachable`.",
		Audience: api.AudienceInternal, Status: api.StatusDone, Errors: licenseCallErrors,
	}, guard.InstanceAdmin(), func(ctx context.Context, _ guard.SessionUser, in *activateInput) (*statusOutput, error) {
		key, hasKey := trimmed(in.Body.Key)
		token, hasToken := trimmed(in.Body.ActivationToken)
		if !hasKey && !hasToken {
			return nil, apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{}, Message: "expected key or activationToken to be present"}})
		}
		if hasKey {
			token = ""
		}
		replace := in.Body.Replace != nil && *in.Body.Replace
		status, err := svc.ActivateInstance(ctx, key, token, replace)
		return statusOutputOf(svc, status, err)
	})

	api.Register(a, api.Operation{
		ID: "pasteLicenseCert", Method: http.MethodPost, Path: "/license/cert", Tags: []string{licenseTag},
		Summary: "Store a pasted cert",
		Description: "Instance admin only. For air-gapped instances or the cert of our own deployment. 400 with the rejection code when it does not " +
			"verify; 409 `older_cert` when the license already had a newer one.",
		Audience: api.AudienceInternal, Status: api.StatusDone, Errors: licenseCallErrors,
	}, guard.InstanceAdmin(), func(ctx context.Context, _ guard.SessionUser, in *certInput) (*statusOutput, error) {
		cert := strings.TrimSpace(in.Body.Cert)
		if cert == "" {
			return nil, issue("cert", "expected length >= 1")
		}
		status, err := svc.InstallInstanceCert(ctx, cert)
		return statusOutputOf(svc, status, err)
	})

	api.Register(a, api.Operation{
		ID: "renewLicense", Method: http.MethodPost, Path: "/license/renew", Tags: []string{licenseTag},
		Summary: "Renew the cert now",
		Description: "Instance admin only. Renews the cert at the license server and stores it. Errors as in activate; 409 `not_activated` when " +
			"the instance has no renewal token. A failure keeps the stored cert.",
		Audience: api.AudienceInternal, Status: api.StatusDone, Errors: licenseCallErrors,
	}, guard.InstanceAdmin(), func(ctx context.Context, _ guard.SessionUser, _ *struct{}) (*statusOutput, error) {
		status, err := svc.RenewInstance(ctx)
		return statusOutputOf(svc, status, err)
	})
}

func registerRefresh(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "refreshOrgCert", Method: http.MethodPost, Path: "/license/org-cert/refresh", Tags: []string{licenseTag},
		Summary: "Ask the license server for the current cert of the active organization",
		Description: "Owner of the active organization only. The cert is verified and stored as for a push, and must name this organization. " +
			"404 when the instance has no license source: nothing is written and the license server is not called.",
		Audience: api.AudienceInternal, Status: api.StatusDone,
		Errors: append([]apierr.Code{apierr.NotFound, apierr.LicenseNotFound}, licenseCallErrors...),
		// Owner only (the admin role cannot delete the organization).
	}, guard.Can("organization", "delete"),
		func(ctx context.Context, t guard.Tenant, _ *struct{}) (*orgOutput, error) {
			ent, err := svc.Entitlements(ctx, t.TenantID)
			if err != nil {
				return nil, err
			}
			// Without a license source the route does not exist: nothing is written, the license server is not called.
			orgID, err := svc.RefreshOrgCert(ctx, t.TenantID, ent.License != nil)
			if err != nil {
				return nil, err
			}
			out := &orgOutput{}
			out.Body.OrgID = orgID
			return out, nil
		})
}

func statusOutputOf(svc *Service, status Status, err error) (*statusOutput, error) {
	if err != nil {
		return nil, err
	}
	link := svc.PurchaseURL(status.InstanceID, "")
	return &statusOutput{Body: statusBodyOf(status, link)}, nil
}

// orgCertPushPath is where the license server pushes the cert of one organization. It is outside the /api/v1
// contract on purpose: the capped body and the rate limit must run before anything else reads the request.
const orgCertPushPath = "/api/license/org-cert"

const (
	// orgCertBodyLimit caps the body of a push (413 over it).
	orgCertBodyLimit = 64 * 1024
	// orgCertRate is how many pushes one client address may make in orgCertWindow.
	orgCertRate   = 30
	orgCertWindow = time.Minute
	// maxRateKeys is how many client addresses a node keeps windows for.
	maxRateKeys = 10_000
)

// windows is a fixed-window counter per key, in memory and per node.
type windows struct {
	mu      sync.Mutex
	entries map[string]window
}

type window struct {
	start time.Time
	count int
}

// allow counts one use of key and reports whether it is within the given number of uses per span.
func (w *windows) allow(key string, uses int, span time.Duration, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	cur, ok := w.entries[key]
	if !ok || now.Sub(cur.start) >= span {
		for old := range w.entries {
			if len(w.entries) < maxRateKeys {
				break
			}
			delete(w.entries, old)
		}
		w.entries[key] = window{start: now, count: 1}
		return true
	}
	cur.count++
	w.entries[key] = cur
	return cur.count <= uses
}

// plainError answers with the envelope of a plain HTTP error: the generic code of the status, never defined.
func plainError(w http.ResponseWriter, status int, code apierr.Code, message string, data any) {
	body := map[string]any{"defined": false, "code": code, "status": status, "message": message}
	if data != nil {
		body["data"] = data
	}
	if status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", strconv.Itoa(int(orgCertWindow.Seconds())))
	}
	httpserver.WriteJSON(w, status, body)
}

// genericCode is the code of the plain HTTP error of a status.
func genericCode(status int) apierr.Code {
	switch status {
	case http.StatusBadRequest:
		return apierr.BadRequest
	case http.StatusConflict:
		return apierr.Conflict
	case http.StatusNotFound:
		return apierr.NotFound
	case http.StatusServiceUnavailable:
		return apierr.Unavailable
	}
	return apierr.Internal
}

// registerOrgCertPush mounts the push of an org cert. The license server pushes the cert of one organization here
// (per-organization licence). No session and no secret: the signature of the cert is the authentication, and the cert
// must verify, have scope org, be bound to this instance and name an org that exists. 400 with the rejection code
// otherwise; 409 older_cert when the license already had a newer cert. The route is open, so it is limited per client
// address (in memory, per node) and its body is capped at 64 KiB (413), to keep it from burning CPU or memory.
func registerOrgCertPush(a *api.API, svc *Service) {
	limiter := &windows{entries: map[string]window{}}
	api.Raw(a, http.MethodPost, orgCertPushPath, guard.None(), func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) {
		if !limiter.allow("org-cert:"+auth.ClientIP(r, svc.cfg.TrustedIPHeader), orgCertRate, orgCertWindow, svc.now()) {
			plainError(w, http.StatusTooManyRequests, apierr.RateLimited, "Too many requests", nil)
			return
		}
		cert, ok := readCert(w, r)
		if !ok {
			return
		}
		orgID, err := svc.InstallOrgCert(r.Context(), cert, "")
		if err != nil {
			var de *apierr.Error
			if !errors.As(err, &de) {
				a.WriteError(w, err)
				return
			}
			status := apierr.Status(de.Code)
			plainError(w, status, genericCode(status), de.Message, de.Data)
			return
		}
		httpserver.WriteJSON(w, http.StatusOK, map[string]string{"orgId": orgID})
	})
}

// readObject parses the whole body as one JSON object, like JSON.parse: keys are matched exactly and anything after
// the object is an error.
func readObject(body io.Reader) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(body)
	var fields map[string]json.RawMessage
	if err := dec.Decode(&fields); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("trailing data after the JSON value")
		}
		return nil, err
	}
	return fields, nil
}

// readCert reads the body of a push: JSON with a cert of 1 to 65536 characters once trimmed. It answers the refusal
// itself and returns false.
func readCert(w http.ResponseWriter, r *http.Request) (string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, orgCertBodyLimit)
	fields, err := readObject(r.Body)
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		plainError(w, http.StatusRequestEntityTooLarge, apierr.PayloadTooLarge, "Payload too large", nil)
		return "", false
	case err != nil:
		plainError(w, http.StatusBadRequest, apierr.BadRequest, "Invalid JSON", nil)
		return "", false
	}
	var text *string
	if raw, present := fields["cert"]; present && json.Unmarshal(raw, &text) != nil {
		text = nil
	}
	cert, ok := trimmed(text)
	if !ok || len(utf16.Encode([]rune(cert))) > MaxCertBodyChars {
		plainError(w, http.StatusBadRequest, apierr.BadRequest, "Invalid body", nil)
		return "", false
	}
	return cert, true
}
