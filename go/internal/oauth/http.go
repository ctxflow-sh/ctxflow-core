package oauth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/httpserver"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

const (
	authBase = "/api/auth"
	maxBody  = 1 << 20
)

// Sessions reads the session of a request (the Authenticator of the auth module).
type Sessions interface {
	SessionInfo(r *http.Request) (auth.SessionInfo, error)
}

type routes struct {
	svc      *Service
	sessions Sessions
	log      *slog.Logger
}

// Register mounts the OAuth routes on a: the authorization server under /api/auth, the discovery documents, and the
// consent screens of the contract. With CTXFLOW_OAUTH=off only the contract operations stay.
func Register(a *api.API, svc *Service, sessions Sessions, log *slog.Logger) {
	rt := &routes{svc: svc, sessions: sessions, log: log}
	registerContract(a, svc)
	if !svc.cfg.Enabled {
		return
	}
	raw := func(method, path string, h http.HandlerFunc) {
		api.Raw(a, method, path, guard.None(), func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) { h(w, r) })
	}
	raw(http.MethodGet, authBase+"/oauth2/authorize", rt.authorize)
	raw(http.MethodPost, authBase+"/oauth2/consent", rt.consent)
	raw(http.MethodPost, authBase+"/oauth2/continue", rt.continueFlow)
	raw(http.MethodPost, authBase+"/oauth2/token", rt.token)
	raw(http.MethodPost, authBase+"/oauth2/revoke", rt.revoke)
	raw(http.MethodGet, authBase+"/jwks", rt.jwks)
	if svc.cfg.DCR {
		raw(http.MethodPost, authBase+"/oauth2/register", rt.register)
	}
	for _, p := range []string{"/.well-known/oauth-authorization-server", "/.well-known/oauth-authorization-server/api/auth"} {
		raw(http.MethodGet, p, rt.document(AuthServerMetadata(svc.id, svc.cfg)))
	}
	for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/api/v1/mcp"} {
		raw(http.MethodGet, p, rt.document(ProtectedResourceMetadata(svc.id, svc.id.surface(true))))
	}
	raw(http.MethodGet, "/.well-known/oauth-protected-resource/api/v1", rt.document(ProtectedResourceMetadata(svc.id, svc.id.surface(false))))
}

// fail answers an error of the OAuth wire: the RFC 6749 body, or `{message}` for a refusal with no error code.
func (rt *routes) fail(w http.ResponseWriter, err error) {
	var ref *RefusalError
	var de *apierr.Error
	switch {
	case errors.As(err, &ref):
		if ref.Challenge != "" {
			w.Header().Set("WWW-Authenticate", ref.Challenge)
		}
		w.Header().Set("Cache-Control", "no-store")
		if ref.Status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "60")
		}
		if ref.Code == "" {
			httpserver.WriteJSON(w, ref.Status, map[string]string{"message": ref.Description})
			return
		}
		httpserver.WriteJSON(w, ref.Status, map[string]string{"error": ref.Code, "error_description": ref.Description})
	case errors.As(err, &de):
		httpserver.WriteJSON(w, apierr.Status(de.Code), map[string]string{"message": de.Message})
	default:
		rt.log.Error("oauth: request failed", "error", err.Error())
		httpserver.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error", "error_description": "Internal server error"})
	}
}

func (rt *routes) session(r *http.Request) *Session {
	info, err := rt.sessions.SessionInfo(r)
	if err != nil {
		return nil
	}
	return &Session{ID: info.ID, UserID: info.UserID, ActiveOrganizationID: info.ActiveOrganizationID, CreatedAt: info.CreatedAt, EmailVerified: info.EmailVerified}
}

// redirect sends the browser to url; a caller that asks for JSON gets the address in a body instead.
func (rt *routes) redirect(w http.ResponseWriter, r *http.Request, to string, asJSON bool) {
	if asJSON || strings.Contains(r.Header.Get("Accept"), "application/json") {
		httpserver.WriteJSON(w, http.StatusOK, map[string]any{"redirect": true, "url": to})
		return
	}
	w.Header().Set("Location", to)
	w.WriteHeader(http.StatusFound)
}

func (rt *routes) authorize(w http.ResponseWriter, r *http.Request) {
	to, err := rt.svc.Authorize(r.Context(), rt.svc.RequestOf(r.URL.RawQuery, rt.session(r)))
	if err != nil {
		rt.fail(w, err)
		return
	}
	rt.redirect(w, r, to, false)
}

// jsonBody decodes a JSON request body into v.
func jsonBody(r *http.Request, v any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		return &RefusalError{Status: http.StatusRequestEntityTooLarge, Code: "invalid_request", Description: "Payload too large"}
	}
	if json.Unmarshal(body, v) != nil {
		return refuse("invalid_request", "Invalid JSON body")
	}
	return nil
}

func (rt *routes) consent(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Accept     bool   `json:"accept"`
		Scope      string `json:"scope"`
		OAuthQuery string `json:"oauth_query"`
	}
	if err := jsonBody(r, &body); err != nil {
		rt.fail(w, err)
		return
	}
	to, err := rt.svc.Consent(r.Context(), ConsentRequest{Accept: body.Accept, Scope: body.Scope, OAuthQuery: body.OAuthQuery, Session: rt.session(r)})
	if err != nil {
		rt.fail(w, err)
		return
	}
	rt.redirect(w, r, to, true)
}

func (rt *routes) continueFlow(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PostLogin  bool   `json:"postLogin"`
		OAuthQuery string `json:"oauth_query"`
	}
	if err := jsonBody(r, &body); err != nil {
		rt.fail(w, err)
		return
	}
	if !body.PostLogin {
		rt.fail(w, refuse("invalid_request", "Missing parameters"))
		return
	}
	to, err := rt.svc.Continue(r.Context(), body.OAuthQuery, rt.session(r))
	if err != nil {
		rt.fail(w, err)
		return
	}
	rt.redirect(w, r, to, true)
}

// tokenRequest reads the form (or JSON body) and the Basic credentials of a token or revoke request.
func tokenRequest(r *http.Request) (TokenRequest, error) {
	in := TokenRequest{Form: url.Values{}}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		return in, refuse("invalid_request", "Payload too large")
	}
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		var m map[string]any
		if json.Unmarshal(body, &m) != nil {
			return in, refuse("invalid_request", "Invalid JSON body")
		}
		for k, v := range m {
			if s, ok := v.(string); ok {
				in.Form.Set(k, s)
			}
		}
	} else if in.Form, err = url.ParseQuery(string(body)); err != nil {
		return in, refuse("invalid_request", "Invalid form body")
	}
	if h, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Basic "); ok {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(h))
		id, secret, found := strings.Cut(string(raw), ":")
		if err != nil || !found {
			return in, &RefusalError{Status: 401, Code: "invalid_client", Description: "invalid Authorization header", Challenge: `Basic realm="oauth"`}
		}
		in.BasicID, _ = url.QueryUnescape(id)
		in.BasicSecret, _ = url.QueryUnescape(secret)
		in.HasBasic = true
	}
	return in, nil
}

func (rt *routes) token(w http.ResponseWriter, r *http.Request) {
	in, err := tokenRequest(r)
	if err == nil {
		var out map[string]any
		if out, err = rt.svc.Token(r.Context(), in); err == nil {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Pragma", "no-cache")
			httpserver.WriteJSON(w, http.StatusOK, out)
			return
		}
	}
	rt.fail(w, err)
}

func (rt *routes) revoke(w http.ResponseWriter, r *http.Request) {
	in, err := tokenRequest(r)
	if err == nil {
		err = rt.svc.Revoke(r.Context(), in)
	}
	if err != nil {
		rt.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

func (rt *routes) register(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := jsonBody(r, &body); err != nil {
		rt.fail(w, err)
		return
	}
	out, err := rt.svc.RegisterClient(r.Context(), body)
	if err != nil {
		rt.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusCreated, out)
}

func (rt *routes) jwks(w http.ResponseWriter, r *http.Request) {
	doc, err := rt.svc.JWKS(r.Context())
	if err != nil {
		rt.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpserver.WriteJSON(w, http.StatusOK, doc)
}

func (rt *routes) document(doc map[string]any) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=300")
		httpserver.WriteJSON(w, http.StatusOK, doc)
	}
}

// ---- consent screens (contract) ----------------------------------------------------------------------------------

const oauthTag = "OAuth"

type consentClientInput struct {
	ClientID    string `query:"clientId" required:"true" minLength:"1" maxLength:"2048"`
	RedirectURI string `query:"redirectUri" minLength:"1" maxLength:"2048"`
}

type organizationDTO struct {
	ID   string `json:"id" minLength:"1"`
	Name string `json:"name"`
	Role string `json:"role"`
}

type consentClientDTO struct {
	ClientID              string            `json:"clientId"`
	Name                  string            `json:"name"`
	Origin                string            `json:"origin" enum:"cimd,cli,dcr,builtin"`
	Host                  *string           `json:"host" nullable:"true"`
	RedirectsBound        bool              `json:"redirectsBound"`
	RedirectURIRegistered bool              `json:"redirectUriRegistered"`
	Organizations         []organizationDTO `json:"organizations"`
}

type connectedAppDTO struct {
	ID               string  `json:"id" minLength:"1"`
	ClientName       string  `json:"clientName"`
	Origin           string  `json:"origin" enum:"cimd,cli,dcr,builtin"`
	Host             *string `json:"host" nullable:"true"`
	RedirectsBound   bool    `json:"redirectsBound"`
	OrganizationID   *string `json:"organizationId" nullable:"true" minLength:"1"`
	OrganizationName *string `json:"organizationName" nullable:"true"`
	ApprovedAt       string  `json:"approvedAt" format:"date-time"`
	LastUsedAt       *string `json:"lastUsedAt" nullable:"true" format:"date-time"`
}

type revokeInput struct {
	ConsentID string `path:"consentId" minLength:"1"`
}

type okBody struct {
	OK bool `json:"ok" enum:"true"`
}

func registerContract(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "getOAuthConsentClient", Method: http.MethodGet, Path: "/oauth/consent-client", Tags: []string{oauthTag},
		Summary:     "The client of an authorization request, for the consent page",
		Description: "Name, how it registered, whether the redirect address is registered, and the organizations of the caller with their role. NOT_FOUND for an unknown or disabled client.",
		Audience:    api.AudienceInternal, Status: api.StatusDone, Errors: []apierr.Code{apierr.NotFound},
	}, guard.Session(), func(ctx context.Context, u guard.SessionUser, in *consentClientInput) (*struct{ Body consentClientDTO }, error) {
		var redirect *string
		if in.RedirectURI != "" {
			redirect = &in.RedirectURI
		}
		c, err := svc.ConsentClientOf(ctx, u.UserID, in.ClientID, redirect)
		if err != nil {
			return nil, err
		}
		orgs := slicesx.Map(c.Organizations, func(o Organization) organizationDTO { return organizationDTO(o) })
		return &struct{ Body consentClientDTO }{consentClientDTO{
			ClientID: c.ClientID, Name: c.Name, Origin: string(c.Origin), Host: c.Host,
			RedirectsBound: c.RedirectsBound, RedirectURIRegistered: c.RedirectURIRegistered, Organizations: orgs,
		}}, nil
	})

	api.Register(a, api.Operation{
		ID: "listOAuthConsents", Method: http.MethodGet, Path: "/account/oauth-consents", Tags: []string{oauthTag},
		Summary:     "Apps the caller approved, newest first",
		Description: "Only the caller's own consents, in any organization.",
		Audience:    api.AudienceInternal, Status: api.StatusDone,
	}, guard.Session(), func(ctx context.Context, u guard.SessionUser, _ *struct{}) (*struct{ Body []connectedAppDTO }, error) {
		apps, err := svc.ListConnectedApps(ctx, u.UserID)
		if err != nil {
			return nil, err
		}
		out := make([]connectedAppDTO, len(apps))
		for i, c := range apps {
			out[i] = connectedAppDTO{
				ID: c.ID, ClientName: c.ClientName, Origin: string(c.Origin), Host: c.Host, RedirectsBound: c.RedirectsBound,
				OrganizationID: c.OrganizationID, OrganizationName: c.OrganizationName, ApprovedAt: wire.ISO(c.ApprovedAt), LastUsedAt: wire.ISOPtr(c.LastUsedAt),
			}
		}
		return &struct{ Body []connectedAppDTO }{out}, nil
	})

	api.Register(a, api.Operation{
		ID: "revokeOAuthConsent", Method: http.MethodPost, Path: "/account/oauth-consents/{consentId}/revoke", Tags: []string{oauthTag},
		Summary:     "Revokes an app the caller approved",
		Description: "The app stops working at once and its refresh tokens are deleted. Only the owner of the consent can revoke it.",
		Audience:    api.AudienceInternal, Status: api.StatusDone, Errors: []apierr.Code{apierr.NotFound},
	}, guard.Session(), func(ctx context.Context, u guard.SessionUser, in *revokeInput) (*struct{ Body okBody }, error) {
		if err := svc.RevokeConsent(ctx, u.UserID, in.ConsentID); err != nil {
			return nil, err
		}
		return &struct{ Body okBody }{okBody{OK: true}}, nil
	})
}
