//go:build integration

package ingest

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// wireStatus is the rejection part of the environment status the console shows.
type wireStatus struct {
	State     string
	Rejection struct{ KeyID, Reason string }
}

// awaitRejection waits for the rejection a key records after its response and returns the key state.
func awaitRejection(t testing.TB, tenant harness.Tenant, reason string) harness.IngestKeyState {
	t.Helper()
	return harness.Eventually(t, 10*time.Second, func() (harness.IngestKeyState, bool) {
		k := harness.IngestKeyOf(t, tenant)
		return k, k.LastRejectionReason != nil && *k.LastRejectionReason == reason
	})
}

// assertRejectedStatus reads the environment status and checks it shows the rejection of the key.
func (w *wireSuite) assertRejectedStatus(t testing.TB, cookie string, tenant harness.Tenant, reason string) {
	t.Helper()
	got := harness.OK[wireStatus](t, harness.Get(t, w.s, harness.Credential{Cookie: cookie}, "/api/v1/environments/"+tenant.EnvironmentID+"/status"))
	if got.State != "rejected" || got.Rejection.KeyID != tenant.KeyID || got.Rejection.Reason != reason {
		t.Errorf("status %+v, want rejected by key %s: %s", got, tenant.KeyID, reason)
	}
}

// revoked records 'revoked', shows it in the status, and the next accepted request touches the key again.
func (w *wireSuite) revoked(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "wire-revoked")
	owner := harness.Credential{Cookie: cookie}
	harness.API(t, w.s, owner, http.MethodPost,
		"/api/v1/projects/"+tenant.ProjectID+"/environments/"+tenant.EnvironmentID+"/api-keys/"+tenant.KeyID+"/revoke", map[string]any{}).
		RequireStatus(t, http.StatusOK)
	first := w.post(t, tenant, harness.WireRequest{Format: harness.WireJSON, Body: wireValid(t, harness.WireJSON)})
	if first.Status != http.StatusUnauthorized {
		t.Fatalf("revoked key -> %d, want 401: %s", first.Status, first.Body)
	}
	unauthenticated := harness.RPCStatus{Code: wireRPCUnauthenticated, Message: "unauthenticated"}
	harness.Equal(t, "error body", harness.DecodeRPCStatus(t, first, harness.WireJSON), unauthenticated)
	recorded := awaitRejection(t, tenant, "revoked")
	harness.Deref(t, recorded.LastRejectedAt, "last_rejected_at")
	harness.Equal(t, "last_used_at", recorded.LastUsedAt, (*string)(nil))
	harness.Equal(t, "ledger rows", harness.One[int](t, `select count(*)::int from evidence_event where environment_id = $1`, tenant.EnvironmentID), 0)

	// a protobuf request with the revoked key is refused the same way
	second := w.post(t, tenant, harness.WireRequest{Format: harness.WireProtobuf, Body: wireValid(t, harness.WireProtobuf)})
	if second.Status != http.StatusUnauthorized {
		t.Fatalf("revoked key, protobuf -> %d, want 401", second.Status)
	}
	harness.Equal(t, "error body", harness.DecodeRPCStatus(t, second, harness.WireProtobuf), unauthenticated)
	w.assertRejectedStatus(t, cookie, tenant, "revoked")
}

// wrongSecret records 'wrong_secret' for a known prefix with another secret, and not for what cannot be attributed.
func (w *wireSuite) wrongSecret(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "wire-wrong")
	valid := wireValid(t, harness.WireJSON)
	post := func(req harness.WireRequest) int {
		req.Format, req.Body = harness.WireJSON, valid
		return w.post(t, tenant, req).Status
	}
	if status := post(harness.WireRequest{}); status != http.StatusOK {
		t.Fatalf("accepted request -> %d", status)
	}
	used := harness.IngestKeyUsed(t, tenant)

	notAttributable := []harness.WireRequest{
		{NoAuthorization: true}, {Authorization: "Bearer nope"}, {Authorization: wireUnknownKey}, {Authorization: "Basic Zm9vOmJhcg=="},
	}
	for _, req := range notAttributable {
		if status := post(req); status != http.StatusUnauthorized {
			t.Errorf("request %+v -> %d, want 401", req, status)
		}
	}

	if status := post(harness.WireRequest{Authorization: "Bearer " + tenant.Secret[:12] + "_" + strings.Repeat("A", 43)}); status != http.StatusUnauthorized {
		t.Fatalf("wrong secret -> %d, want 401", status)
	}
	recorded := awaitRejection(t, tenant, "wrong_secret")
	harness.Deref(t, recorded.LastRejectedAt, "last_rejected_at")
	harness.Equal(t, "last_used_at", recorded.LastUsedAt, &used)
	harness.Equal(t, "ledger rows", harness.One[int](t, `select count(*)::int from evidence_event where environment_id = $1`, tenant.EnvironmentID), 3)
	w.assertRejectedStatus(t, cookie, tenant, "wrong_secret")

	// the next accepted request touches the key again, even within the minute
	if status := post(harness.WireRequest{}); status != http.StatusOK {
		t.Fatalf("accepted request after the rejection -> %d", status)
	}
	if again := harness.IngestKeyUsed(t, tenant); again <= used {
		t.Errorf("last_used_at %s, want later than %s", again, used)
	}
}

func TestWireKeyRejections(t *testing.T) {
	w := &wireSuite{s: harness.StartServer(t)}
	t.Run("records 'revoked', shows it in the status, and the next accepted request touches the key again", w.revoked)
	t.Run("records 'wrong_secret' for a known prefix with another secret, and not for anything that cannot be attributed", w.wrongSecret)
}
