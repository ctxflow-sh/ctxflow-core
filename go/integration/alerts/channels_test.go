//go:build integration

package alerts

import (
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	privateEnv = "CTXFLOW_ALLOW_PRIVATE_WEBHOOKS"
	// publicHook is a public address that needs no name resolution; no test sends to it.
	publicHook = "https://1.1.1.1/hooks/"
	slackHook  = "https://hooks.slack.com/services/T0000/B0000/"
)

// channelKeys are the fields of the channel view of the contract, sorted.
var channelKeys = []string{"createdAt", "hint", "id", "lastDelivery", "name", "recipients", "secretState", "type", "updatedAt"}

func channelsPath(projectID string) string    { return projectPath(projectID) + "/alert-channels" }
func channelPath(projectID, id string) string { return channelsPath(projectID) + "/" + id }
func rotateSecretPath(projectID, id string) string {
	return channelPath(projectID, id) + "/rotate-secret"
}

// channelFields is what these tests read of a channel answer.
type channelFields struct {
	ID            string `json:"id"`
	Hint          string `json:"hint"`
	SigningSecret string `json:"signingSecret"`
}

// channelAnswer is a channel response with its raw text, to look for values it must not carry.
type channelAnswer struct {
	channelFields
	raw  string
	keys []string
}

// channelCall calls a channel operation and requires status.
func (f *fixture) channelCall(t *testing.T, method, path string, body any, status int) channelAnswer {
	t.Helper()
	r := harness.API(t, f.s, f.owner, method, path, body).RequireStatus(t, status)
	return channelAnswer{
		channelFields: harness.Decode[channelFields](t, r),
		raw:           string(r.Body),
		keys:          slices.Sorted(maps.Keys(r.Map(t))),
	}
}

func (f *fixture) createChannel(t *testing.T, body map[string]any) channelAnswer {
	t.Helper()
	return f.channelCall(t, http.MethodPost, channelsPath(f.tenant.ProjectID), body, http.StatusCreated)
}

func channelCount(t *testing.T, tenantID string) int {
	t.Helper()
	return harness.One[int](t, `select count(*)::int from alert_channel where tenant_id = $1`, tenantID)
}

// sealed are the stored sealed values of a channel.
func sealed(t *testing.T, id string) []string {
	t.Helper()
	return harness.Rows[string](t, `select v from alert_channel, unnest(array[target_sealed, signing_sealed]) v
		where id = $1 and v is not null`, id)
}

func assertNoneOf(t *testing.T, what, text string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(text, u) {
			t.Errorf("%s carries %q: %s", what, u, text)
		}
	}
}

// secrecySuite creates one channel of a kind and reads it through every operation that answers a channel.
type secrecySuite struct {
	*fixture
	kind, url, newURL string
	// hidden are the values no answer may carry.
	hidden []string
}

// API section: "never in any response: the URL, the signing secret (except below), a sealed value"; webhook create and
// rotate return signingSecret once; hint is the host and the last 4 characters of the URL.
func TestChannelSecretsAreNeverReturned(t *testing.T) {
	f := newFixture(t, "alert-secrets")
	suites := []*secrecySuite{
		{
			fixture: f, kind: "slack", url: slackHook + "slackSecretOneQwE1", newURL: slackHook + "slackSecretTwoRtY2",
			hidden: []string{"slackSecretOne", "slackSecretTwo", "/services/"},
		},
		{
			fixture: f, kind: "webhook", url: publicHook + "hookSecretOne?token=tokenOneZxC3",
			newURL: publicHook + "hookSecretTwo?token=tokenTwoVbN4",
			hidden: []string{"hookSecretOne", "hookSecretTwo", "tokenOne", "tokenTwo", "/hooks/"},
		},
	}
	for _, s := range suites {
		t.Run(s.kind, s.run)
	}
}

func (s *secrecySuite) run(t *testing.T) {
	webhook := s.kind == "webhook"
	made := s.createChannel(t, map[string]any{"name": s.kind, "type": s.kind, "url": s.url})
	path := channelPath(s.tenant.ProjectID, made.ID)
	values := sealed(t, made.ID)
	if len(values) == 0 {
		t.Fatal("no sealed value is stored")
	}
	for _, v := range values {
		assertNoneOf(t, "the database", v, nonEmpty([]string{s.url, made.SigningSecret})...)
	}
	s.hidden = append(s.hidden, values...)
	secrets := []string{s.assertCreated(t, made, webhook)}

	s.assertView(t, "get", s.channelCall(t, http.MethodGet, path, nil, http.StatusOK), s.url, secrets)
	s.assertListed(t, secrets)
	patched := s.channelCall(t, http.MethodPatch, path,
		map[string]any{"name": s.kind + " renamed", "url": s.newURL}, http.StatusOK)
	s.assertView(t, "update", patched, s.newURL, secrets)
	s.hidden = append(s.hidden, sealed(t, made.ID)...)
	if webhook {
		secrets = append(secrets, s.assertRotated(t, made.ID, secrets[0]))
	}
	s.assertView(t, "get after the changes", s.channelCall(t, http.MethodGet, path, nil, http.StatusOK), s.newURL, secrets)
	s.assertListed(t, secrets)
}

// assertCreated checks the create answer and returns the signing secret ("" for a kind with none).
func (s *secrecySuite) assertCreated(t *testing.T, made channelAnswer, webhook bool) string {
	t.Helper()
	want := slices.Clone(channelKeys)
	if webhook {
		want = append(want, "signingSecret")
		slices.Sort(want)
		assertSigningSecret(t, made.SigningSecret)
	}
	harness.Equal(t, "fields of create", made.keys, want)
	assertNoneOf(t, "create", made.raw, s.hidden...)
	assertHint(t, made.Hint, s.url)
	return made.SigningSecret
}

// assertView checks an answer that carries no signing secret.
func (s *secrecySuite) assertView(t *testing.T, what string, got channelAnswer, url string, secrets []string) {
	t.Helper()
	harness.Equal(t, "fields of "+what, got.keys, channelKeys)
	assertNoneOf(t, what, got.raw, s.hidden...)
	assertNoneOf(t, what, got.raw, nonEmpty(append(secrets, "whsec_"))...)
	assertHint(t, got.Hint, url)
}

func (s *secrecySuite) assertListed(t *testing.T, secrets []string) {
	t.Helper()
	r := harness.Get(t, s.s, s.viewer, channelsPath(s.tenant.ProjectID)).RequireStatus(t, http.StatusOK)
	assertNoneOf(t, "list", string(r.Body), s.hidden...)
	assertNoneOf(t, "list", string(r.Body), nonEmpty(append(secrets, "whsec_", "signingSecret"))...)
}

// assertRotated rotates the signing secret and returns the new one.
func (s *secrecySuite) assertRotated(t *testing.T, id, old string) string {
	t.Helper()
	got := s.channelCall(t, http.MethodPost, rotateSecretPath(s.tenant.ProjectID, id), nil, http.StatusOK)
	assertSigningSecret(t, got.SigningSecret)
	if got.SigningSecret == old {
		t.Error("rotate answered the old signing secret")
	}
	assertNoneOf(t, "rotate", got.raw, append(slices.Clone(s.hidden), old)...)
	return got.SigningSecret
}

func nonEmpty(values []string) []string {
	return harness.Select(values, func(v string) bool { return v != "" })
}

// assertHint: "for slack/webhook the host and the last 4 characters of the URL".
func assertHint(t *testing.T, hint, url string) {
	t.Helper()
	host, _, _ := strings.Cut(strings.TrimPrefix(url, "https://"), "/")
	if !strings.Contains(hint, host) || !strings.HasSuffix(hint, url[len(url)-4:]) {
		t.Errorf("hint %q: want the host %q and the last 4 characters of the URL", hint, host)
	}
}

// connections is a loopback server that counts the TCP connections it accepts.
type connections struct {
	*httptest.Server
	count atomic.Int32
}

func newConnections(t *testing.T, tls bool) *connections {
	t.Helper()
	c := &connections{}
	c.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	c.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			c.count.Add(1)
		}
	}
	if tls {
		c.StartTLS()
	} else {
		c.Start()
	}
	t.Cleanup(c.Close)
	return c
}

// Validation: "webhook: https only; the host must resolve to public addresses (no loopback, private, link-local,
// metadata). Checked at create and update [...]. A refused URL is never connected to."
func TestPrivateWebhookURLIsRefused(t *testing.T) {
	f := newFixture(t, "alert-private")
	secure, plain := newConnections(t, true), newConnections(t, false)
	urls := []struct{ name, url string }{
		{"loopback over https", secure.URL + "/hook"},
		{"loopback over http", plain.URL + "/hook"},
		{"a name that resolves to loopback", strings.Replace(secure.URL, "127.0.0.1", "localhost", 1) + "/hook"},
		{"private network", "https://10.0.0.1/hook"},
		{"link-local metadata", "https://169.254.169.254/latest/meta-data"},
		{"IPv6 loopback", "https://[::1]/hook"},
		{"public address over http", "http://1.1.1.1/hook"},
	}
	kept := f.createChannel(t, map[string]any{"name": "public", "type": "webhook", "url": publicHook + "kept"})
	before := harness.SnapshotTenant(t, f.tenant.TenantID)
	for _, u := range urls {
		t.Run(u.name, func(t *testing.T) {
			body := map[string]any{"name": u.name, "type": "webhook", "url": u.url}
			harness.AssertCode(t, harness.API(t, f.s, f.owner, http.MethodPost, channelsPath(f.tenant.ProjectID), body),
				http.StatusBadRequest, "VALIDATION")
			harness.AssertCode(t, harness.API(t, f.s, f.owner, http.MethodPatch, channelPath(f.tenant.ProjectID, kept.ID),
				map[string]any{"url": u.url}), http.StatusBadRequest, "VALIDATION")
			harness.AssertUnchanged(t, f.tenant.TenantID, before)
		})
	}
	harness.Equal(t, "channels", channelCount(t, f.tenant.TenantID), 1)
	harness.Equal(t, "connections (https, http)", [2]int32{secure.count.Load(), plain.count.Load()}, [2]int32{0, 0})
}

// Validation: the address is "checked at create and update and again on every connection": a channel stored while
// private addresses were allowed is not connected to by a server that does not allow them. Deliveries: "an address
// refused at send time counts as a network error: retried, then failed".
func TestPrivateWebhookURLIsNotConnectedAtSend(t *testing.T) {
	f := newFixtureWith(t, "alert-private-send", harness.WithEnv(privateEnv, "1"))
	target := newConnections(t, false)
	channel := f.createChannel(t, map[string]any{"name": "local", "type": "webhook", "url": target.URL + "/hook"})
	id := f.ruleTo(t, channel.ID)
	f.fire(t, id)
	strict := newServer(t)
	start := time.Now()
	got := harness.RunInstanceKind(t, strict, deliverKind)
	harness.Equal(t, "status, error", [2]string{got.Status, got.Error}, [2]string{"succeeded", ""})
	harness.Equal(t, "connections", target.count.Load(), int32(0))
	row := harness.Only(t, deliveries(t, channel.ID), "deliveries")
	harness.Equal(t, "status, attempts, no HTTP status, not sent",
		[4]any{row.Status, row.Attempts, row.LastStatus == nil, row.SentAt == nil}, [4]any{"pending", 1, true, true})
	assertNextAttemptInOneMinute(t, row, start)
}
