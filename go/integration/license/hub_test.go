//go:build integration

package license

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	// publicHub is the hub an instance with no CTXFLOW_HUB_URL calls and links to.
	publicHub = "https://hub.ctxflow.sh"
	// publicHubConnect is what a proxy records for a call to the public hub.
	publicHubConnect = "CONNECT hub.ctxflow.sh:443"
	// secureBaseURL is a public https URL of the instance, needed for the organization purchase link.
	secureBaseURL = "https://core.example.test"
)

// proxyRecorder is a local proxy that records every request and refuses it, so that no test reaches a real host.
type proxyRecorder struct {
	url   string
	mu    sync.Mutex
	calls []string
}

func startProxyRecorder(t *testing.T) *proxyRecorder {
	t.Helper()
	p := &proxyRecorder{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.calls = append(p.calls, r.Method+" "+r.Host)
		p.mu.Unlock()
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(server.Close)
	p.url = server.URL
	return p
}

// env sends every outgoing call of a server to the recorder (loopback addresses are never proxied).
func (p *proxyRecorder) env() map[string]string {
	return map[string]string{"HTTPS_PROXY": p.url, "HTTP_PROXY": p.url}
}

func (p *proxyRecorder) recorded() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.calls)
}

// waitFor waits until the recorder saw the call, for the calls a server makes in the background.
func (p *proxyRecorder) waitFor(t *testing.T, call string) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !slices.Contains(p.recorded(), call); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %q, the proxy recorded %q", call, p.recorded())
		}
	}
}

// hubLinks are the links to the hub that the license and entitlements reads answer.
type hubLinks struct {
	PurchaseURL string `json:"purchaseUrl"`
	AccountURL  string `json:"accountUrl"`
}

// hubSuite is what the cases of TestLicenseHub share: an instance admin who owns an organization.
type hubSuite struct {
	tenant harness.Tenant
	cookie harness.Credential
	email  string
}

// startCore starts a core with no license source but the variables of env, with its outgoing calls recorded.
func (h *hubSuite) startCore(t *testing.T, env map[string]string) (*harness.Server, *proxyRecorder) {
	t.Helper()
	clearInstance(t)
	proxy := startProxyRecorder(t)
	vars := proxy.env()
	vars["CTXFLOW_INSTANCE_ADMINS"] = h.email
	vars["CTXFLOW_LICENSE_CACHE_SECONDS"] = "0"
	maps.Copy(vars, env)
	return harness.StartServer(t, harness.WithEnvMap(vars)), proxy
}

func (h *hubSuite) links(t *testing.T, s *harness.Server, path string) hubLinks {
	t.Helper()
	r := harness.Get(t, s, h.cookie, path).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	return harness.Decode[hubLinks](t, r)
}

// An empty or unset CTXFLOW_HUB_URL means the public hub, for license calls and links;
// with a value, that value.
func TestLicenseHub(t *testing.T) {
	tenant := harness.SeedTenant(t, "license-hub")
	owner := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleOwner})
	h := &hubSuite{tenant: tenant, cookie: harness.Credential{Cookie: owner.Cookie}, email: owner.Email}
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"CTXFLOW_HUB_URL unset", map[string]string{}},
		{"CTXFLOW_HUB_URL empty", map[string]string{"CTXFLOW_HUB_URL": ""}},
		// The old variable has no alias: it is ignored.
		{"only the old variable set", map[string]string{"CTXFLOW_LICENSE_SERVER_URL": "http://127.0.0.1:1"}},
	} {
		t.Run(tc.name+": links and an entered key go to the public hub", func(t *testing.T) {
			h.publicHubByDefault(t, tc.env)
		})
		t.Run(tc.name+": CTXFLOW_LICENSE_KEY calls the public hub", func(t *testing.T) {
			h.envKeyCallsPublicHub(t, tc.env)
		})
	}
	t.Run("with a value, license calls and links use it", h.configuredHub)
	t.Run("CTXFLOW_HUB_URL empty: renewal and org cert refresh go to the public hub", h.renewalAndOrgCertByDefault)
}

func (h *hubSuite) publicHubByDefault(t *testing.T, env map[string]string) {
	vars := map[string]string{"CTXFLOW_BASE_URL": secureBaseURL}
	maps.Copy(vars, env)
	s, proxy := h.startCore(t, vars)
	// Behind https the session cookie has the __Secure- prefix.
	secure := *h
	secure.cookie = harness.Credential{Cookie: "__Secure-" + h.cookie.Cookie}
	h = &secure

	id := licenseStatus(t, s, h.cookie).InstanceID
	buy := url.Values{"instance_id": {id}, "instance_url": {secureBaseURL}}
	harness.Equal(t, "instance links", h.links(t, s, "/api/v1/license"), hubLinks{PurchaseURL: publicHub + "/buy?" + buy.Encode(), AccountURL: publicHub + "/"})
	org := h.links(t, s, "/api/v1/entitlements")
	query := url.Values{"instance_id": {id}, "instance_url": {secureBaseURL}, "org_id": {h.tenant.TenantID}}
	harness.Equal(t, "organization links", org, hubLinks{PurchaseURL: publicHub + "/buy/org?" + query.Encode(), AccountURL: publicHub + "/"})
	harness.Equal(t, "calls before a key is entered", len(proxy.recorded()), 0)

	// The request carries the https origin of the instance, which the server now expects.
	r := harness.Raw(t, s, http.MethodPost, "/api/v1/license/activate",
		map[string]string{"Cookie": h.cookie.Cookie, "Origin": secureBaseURL, "Content-Type": "application/json"}, []byte(`{"key":"some-key"}`))
	assertFailure(t, r, http.StatusBadGateway, "unreachable")
	harness.Equal(t, "calls", proxy.recorded(), []string{publicHubConnect})
}

func (h *hubSuite) envKeyCallsPublicHub(t *testing.T, env map[string]string) {
	vars := map[string]string{"CTXFLOW_LICENSE_KEY": "some-key"}
	maps.Copy(vars, env)
	_, proxy := h.startCore(t, vars)

	proxy.waitFor(t, publicHubConnect)
	for _, call := range proxy.recorded() {
		harness.Equal(t, "call", call, publicHubConnect)
	}
}

func (h *hubSuite) configuredHub(t *testing.T) {
	stub := harness.StartLicenseStub(t)
	s, proxy := h.startCore(t, map[string]string{"CTXFLOW_HUB_URL": stub.BaseURL})

	// The instance has no https origin, so the link carries only its id.
	buy := url.Values{"instance_id": {licenseStatus(t, s, h.cookie).InstanceID}}
	harness.Equal(t, "instance links", h.links(t, s, "/api/v1/license"), hubLinks{PurchaseURL: stub.BaseURL + "/buy?" + buy.Encode(), AccountURL: stub.BaseURL + "/"})
	assertFailure(t, harness.API(t, s, h.cookie, http.MethodPost, "/api/v1/license/activate", map[string]any{"key": "no-such-key"}), http.StatusBadRequest, "invalid_credential")
	requests := stub.Requests(t)
	harness.Equal(t, "calls to the configured hub", len(requests), 1)
	harness.Equal(t, "path", requests[0].Path, "/v1/activate")
	harness.Equal(t, "calls elsewhere", len(proxy.recorded()), 0)
}

// renewalAndOrgCertByDefault activates an instance on the stub, then restarts it with an empty CTXFLOW_HUB_URL.
func (h *hubSuite) renewalAndOrgCertByDefault(t *testing.T) {
	stub := harness.StartLicenseStub(t)
	key := "hub-restart-key"
	stub.Control(t, "/control/license", map[string]any{"key": key, "plan": "plan_a", "features": []string{"feature_a"}})
	keys := harness.WithTrustedKeys(stub.Trusted())
	clearInstance(t)
	resetLicense(t)

	t.Run("activated on the configured hub", func(t *testing.T) {
		s := harness.StartServer(t, keys, harness.WithEnvMap(map[string]string{
			"CTXFLOW_INSTANCE_ADMINS": h.email, "CTXFLOW_LICENSE_CACHE_SECONDS": "0", "CTXFLOW_HUB_URL": stub.BaseURL,
		}))
		harness.API(t, s, h.cookie, http.MethodPost, "/api/v1/license/activate", map[string]any{"key": key}).RequireStatus(t, http.StatusOK)
	})

	proxy := startProxyRecorder(t)
	s := harness.StartServer(t, keys, harness.WithEnvMap(proxy.env()), harness.WithEnvMap(map[string]string{
		"CTXFLOW_INSTANCE_ADMINS": h.email, "CTXFLOW_LICENSE_CACHE_SECONDS": "0", "CTXFLOW_HUB_URL": "",
	}))
	harness.Equal(t, "state after the restart", licenseStatus(t, s, h.cookie).State, "active")
	harness.Equal(t, "calls before a renewal", len(proxy.recorded()), 0)

	assertFailure(t, harness.API(t, s, h.cookie, http.MethodPost, "/api/v1/license/renew", nil), http.StatusBadGateway, "unreachable")
	harness.Equal(t, "renewal calls", proxy.recorded(), []string{publicHubConnect})

	assertFailure(t, harness.API(t, s, h.cookie, http.MethodPost, "/api/v1/license/org-cert/refresh", map[string]any{}), http.StatusBadGateway, "unreachable")
	harness.Equal(t, "renewal and org cert calls", proxy.recorded(), []string{publicHubConnect, publicHubConnect})
}
