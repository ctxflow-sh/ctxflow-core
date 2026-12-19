//go:build integration

// Package envkeys tests the ingest API keys of an environment (create, list, rotate, revoke), their use on
// POST /v1/traces and GET /v1/whoami, and who may manage them. Written from the API spec (go/openapi.json).
package envkeys

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// keyBody is the summary of an ingest key (EnvkeysKeyBody); the JSON names match the fields case-insensitively.
type keyBody struct {
	ID, Name, Prefix, CreatedAt                                              string
	LastUsedAt, RevokedAt, LastRejectedAt, LastRejectionReason, ReplacedByID *string
}

// createdKey is a key as created or rotated: the summary and the one-time secret.
type createdKey struct {
	keyBody
	Secret string
}

var secretShape = regexp.MustCompile(`^ctx_[0-9a-f]{8}_[A-Za-z0-9_-]{43}$`)

// emptyBatch is an OTLP request with no spans: enough to authenticate an ingest key.
var emptyBatch = map[string]any{"resourceSpans": []any{}}

type keySuite struct {
	s *harness.Server
	w *harness.World
}

func TestAPIKeys(t *testing.T) {
	s := harness.StartServer(t)
	f := &keySuite{s: s, w: harness.SeedWorld(t, s)}
	t.Run("ingest key lifecycle: create, use, rotate, revoke", func(t *testing.T) {
		t.Run("walks the life of a key with response, database and read back at each step", f.lifecycle)
		t.Run("reports the newest event of the environment as lastEventAt on /v1/whoami", f.lastEventAt)
		t.Run("trims the name and accepts exactly 80 characters", f.trimsName)
	})
	t.Run("roles on the key endpoints", func(t *testing.T) {
		f.roles(t)
		t.Run("answers 401 UNAUTHORIZED to a request without credentials and changes nothing", f.noCredentials)
	})
	t.Run("another organization's ids", func(t *testing.T) {
		f.otherOrganization(t)
		t.Run("limits a service key of one project to it: another project of the same organization is 404", f.limitedServiceKey)
		t.Run("answers 404 NOT_FOUND to a create on a soft-deleted environment and persists nothing", f.deletedEnvironment)
	})
	t.Run("invalid input", f.invalidInput)
	t.Run("a request the key cannot authenticate", f.unauthenticatedKeys)
}

func (f *keySuite) path(org harness.WorldOrg) string {
	return "/api/v1/projects/" + org.Tenant.ProjectID + "/environments/" + org.Tenant.EnvironmentID + "/api-keys"
}

func (f *keySuite) call(t *testing.T, cred harness.Credential, method, path string, body any) harness.Resp {
	t.Helper()
	return harness.API(t, f.s, cred, method, path, body)
}

func (f *keySuite) list(t *testing.T, cred harness.Credential, org harness.WorldOrg) []keyBody {
	t.Helper()
	return harness.OK[[]keyBody](t, f.call(t, cred, http.MethodGet, f.path(org), nil))
}

func (f *keySuite) create(t *testing.T, cred harness.Credential, org harness.WorldOrg, name string) createdKey {
	t.Helper()
	return harness.OK[createdKey](t, f.call(t, cred, http.MethodPost, f.path(org), map[string]any{"name": name}))
}

func (f *keySuite) rotate(t *testing.T, cred harness.Credential, org harness.WorldOrg, id, name string) harness.Resp {
	t.Helper()
	return f.call(t, cred, http.MethodPost, f.path(org)+"/"+id+"/rotate", map[string]any{"name": name})
}

func (f *keySuite) revoke(t *testing.T, cred harness.Credential, org harness.WorldOrg, id string) harness.Resp {
	t.Helper()
	return f.call(t, cred, http.MethodPost, f.path(org)+"/"+id+"/revoke", map[string]any{})
}

func (f *keySuite) owner() harness.Credential {
	return harness.Credential{Cookie: f.w.A.Cookies[harness.RoleOwner]}
}

func keyRow(t *testing.T, id string) harness.Doc { return harness.RowDoc(t, "api_key", id) }

func keyCount(t *testing.T, environmentID string) int {
	t.Helper()
	return harness.One[int](t, `select count(*)::int from api_key where environment_id = $1`, environmentID)
}

func sha256Hex(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// assertUnauthenticated checks the 401 of the key endpoints: {code: 16, message: "unauthenticated"} and
// WWW-Authenticate: Bearer.
func assertUnauthenticated(t *testing.T, r harness.Resp) {
	t.Helper()
	if r.Status != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401: %s", r.Status, r.Body)
	}
	harness.Equal(t, "401 body", r.Map(t), map[string]any{"code": float64(16), "message": "unauthenticated"})
	harness.Equal(t, "WWW-Authenticate", r.Header.Get("WWW-Authenticate"), "Bearer")
}

// whoami calls GET /v1/whoami with an ingest key secret (none when empty).
func (f *keySuite) whoami(t *testing.T, secret string) harness.Resp {
	t.Helper()
	headers := map[string]string{}
	if secret != "" {
		headers["Authorization"] = "Bearer " + secret
	}
	return harness.Raw(t, f.s, http.MethodGet, "/v1/whoami", headers, nil)
}

// lifecycle is the state of one walk through the life of a key.
type lifecycle struct {
	t       *testing.T
	f       *keySuite
	a       harness.WorldOrg
	owner   harness.Credential
	beforeB harness.TenantSnapshot
	seedKey harness.Doc
	k1, k2  createdKey
	// revokedK2 is the revoke answer of k2 and k2Revoked its row after it.
	revokedK2 keyBody
	k2Revoked harness.Doc
}

func (f *keySuite) lifecycle(t *testing.T) {
	l := &lifecycle{
		t: t, f: f, a: f.w.A, owner: f.owner(),
		beforeB: harness.SnapshotTenant(t, f.w.B.Tenant.TenantID),
		seedKey: keyRow(t, f.w.A.Tenant.KeyID),
	}
	l.create()
	l.useOnWhoami()
	l.useOnTraces()
	l.rotate()
	l.revoke()
	l.revokedKeyIsRejected()
	l.secondRevoke()
	l.rotateAgain()
	l.revokedKeepsLink()
	l.wrongSecret()
	harness.AssertUnchanged(t, f.w.B.Tenant.TenantID, l.beforeB)
}

func (l *lifecycle) create() {
	t, a := l.t, l.a
	env := harness.RowDoc(t, "environment", a.Tenant.EnvironmentID)
	countBefore := keyCount(t, a.Tenant.EnvironmentID)

	l.k1 = l.f.create(t, l.owner, a, "  first  ")
	k1 := l.k1
	harness.Equal(t, "name", k1.Name, "first")
	if !secretShape.MatchString(k1.Secret) || k1.Prefix != k1.Secret[:12] {
		t.Errorf("secret %q, prefix %q", k1.Secret, k1.Prefix)
	}
	harness.Equal(t, "fresh key", keyBody{ID: k1.ID, Name: "first", Prefix: k1.Prefix, CreatedAt: k1.CreatedAt}, k1.keyBody)
	row := keyRow(t, k1.ID)
	for column, want := range map[string]string{
		"tenant_id": a.Tenant.TenantID, "project_id": a.Tenant.ProjectID, "environment_id": a.Tenant.EnvironmentID,
		"name": "first", "prefix": k1.Prefix, "hash": sha256Hex(k1.Secret), "created_by": a.UserIDs[harness.RoleOwner],
	} {
		harness.Equal(t, "column "+column, row.Str(t, column), want)
	}
	for _, column := range []string{"last_used_at", "revoked_at", "last_rejected_at", "last_rejection_reason", "replaced_by_id"} {
		if !row.IsNull(column) {
			t.Errorf("column %s = %v, want NULL", column, row[column])
		}
	}
	harness.AssertSameInstant(t, "createdAt", k1.CreatedAt, row.Time(t, "created_at"))
	if strings.Contains(harness.JSON(t, row), k1.Secret) {
		t.Error("the secret is stored in the row")
	}
	harness.Equal(t, "key count", keyCount(t, a.Tenant.EnvironmentID), countBefore+1)
	harness.Equal(t, "the seed key", keyRow(t, a.Tenant.KeyID), l.seedKey)
	harness.Equal(t, "the environment", harness.RowDoc(t, "environment", a.Tenant.EnvironmentID), env)
	harness.AssertUnchanged(t, l.f.w.B.Tenant.TenantID, l.beforeB)

	resp := l.f.call(t, l.owner, http.MethodGet, l.f.path(a), nil)
	list := harness.OK[[]keyBody](t, resp)
	harness.Equal(t, "first listed key", list[0], k1.keyBody)
	if body := string(resp.Body); strings.Contains(body, k1.Secret) || strings.Contains(body, row.Str(t, "hash")) {
		t.Error("the list shows the secret or the hash")
	}
}

func (l *lifecycle) useOnWhoami() {
	t := l.t
	r := l.f.whoami(t, l.k1.Secret)
	if r.Status != http.StatusOK || !strings.Contains(r.Header.Get("Cache-Control"), "no-store") {
		t.Fatalf("whoami -> %d, cache-control %q", r.Status, r.Header.Get("Cache-Control"))
	}
	w := harness.ParseWhoami(t, r)
	harness.Equal(t, "whoami", [4]any{w.Project.Name, w.Environment.Name, w.Environment.Kind, w.LastEventAt == nil},
		[4]any{"world-a", "prod", "production", true})
	if !keyRow(t, l.k1.ID).IsNull("last_used_at") {
		t.Error("whoami touched last_used_at")
	}
}

func (l *lifecycle) post(secret string) harness.Resp {
	l.t.Helper()
	return harness.PostTraces(l.t, l.f.s, secret, emptyBatch)
}

func (l *lifecycle) useOnTraces() {
	t := l.t
	// last_used_at is set by the first use and written at most once a minute
	if r := l.post(l.k1.Secret); r.Status != http.StatusOK {
		t.Fatalf("traces -> %d", r.Status)
	}
	used := keyRow(t, l.k1.ID)
	if used.IsNull("last_used_at") {
		t.Fatal("last_used_at not set")
	}
	if r := l.post(l.k1.Secret); r.Status != http.StatusOK {
		t.Fatalf("traces -> %d", r.Status)
	}
	harness.Equal(t, "last_used_at after a second use", keyRow(t, l.k1.ID)["last_used_at"], used["last_used_at"])
	for _, k := range l.f.list(t, l.owner, l.a) {
		if k.ID == l.k1.ID {
			harness.AssertSameInstant(t, "lastUsedAt", *k.LastUsedAt, used.Time(t, "last_used_at"))
		}
	}
}

func (l *lifecycle) rotate() {
	t, a, f := l.t, l.a, l.f
	oldBefore := keyRow(t, l.k1.ID)
	l.k2 = harness.OK[createdKey](t, f.rotate(t, harness.Credential{Cookie: a.Cookies[harness.RoleAdmin]}, a, l.k1.ID, "second"))
	k1, k2 := l.k1, l.k2
	if k2.Name != "second" || k2.ReplacedByID != nil || !secretShape.MatchString(k2.Secret) || k2.ID == k1.ID {
		t.Errorf("rotated key %+v", k2)
	}
	row := keyRow(t, k2.ID)
	for column, want := range map[string]string{
		"tenant_id": a.Tenant.TenantID, "environment_id": a.Tenant.EnvironmentID, "hash": sha256Hex(k2.Secret),
		"prefix": k2.Prefix, "created_by": a.UserIDs[harness.RoleAdmin],
	} {
		harness.Equal(t, "column "+column, row.Str(t, column), want)
	}
	if !row.IsNull("revoked_at") || !row.IsNull("replaced_by_id") {
		t.Error("the new key is revoked or replaced")
	}
	harness.Equal(t, "the old key", keyRow(t, k1.ID), oldBefore.With("replaced_by_id", k2.ID))
	list := f.list(t, l.owner, a)
	harness.Equal(t, "first listed key", list[0], k2.keyBody)
	for _, k := range list {
		if k.ID == k1.ID && (k.ReplacedByID == nil || *k.ReplacedByID != k2.ID || k.RevokedAt != nil) {
			t.Errorf("old key in the list: %+v", k)
		}
	}
	// the old key keeps working
	for _, key := range []createdKey{k1, k2} {
		if r := l.post(key.Secret); r.Status != http.StatusOK {
			t.Errorf("traces with %s -> %d", key.Name, r.Status)
		}
	}
	// an already replaced key cannot be rotated again: 409, nothing changed
	snapA := harness.SnapshotTenant(t, a.Tenant.TenantID)
	harness.AssertCode(t, f.rotate(t, l.owner, a, k1.ID, "third"), http.StatusConflict, "CONFLICT")
	harness.AssertUnchanged(t, a.Tenant.TenantID, snapA)
	harness.AssertUnchanged(t, f.w.B.Tenant.TenantID, l.beforeB)
}

// revoke revokes the replacement: the old key is unlinked and can be rotated again.
func (l *lifecycle) revoke() {
	t, a, f := l.t, l.a, l.f
	k1, k2 := l.k1, l.k2
	before := keyRow(t, k2.ID)
	l.revokedK2 = harness.OK[keyBody](t, f.revoke(t, harness.Credential{Cookie: a.Cookies[harness.RoleMember]}, a, k2.ID))
	if l.revokedK2.ID != k2.ID || l.revokedK2.ReplacedByID != nil || l.revokedK2.RevokedAt == nil {
		t.Fatalf("revoke answer %+v", l.revokedK2)
	}
	l.k2Revoked = keyRow(t, k2.ID)
	harness.AssertSameInstant(t, "revokedAt", *l.revokedK2.RevokedAt, l.k2Revoked.Time(t, "revoked_at"))
	harness.Equal(t, "the revoked row", l.k2Revoked.With("revoked_at", nil), before.With("revoked_at", nil))
	old := keyRow(t, k1.ID)
	if !old.IsNull("replaced_by_id") || !old.IsNull("revoked_at") {
		t.Errorf("the old key is still linked: %v", old)
	}
	for _, k := range f.list(t, l.owner, a) {
		switch k.ID {
		case k2.ID:
			harness.Equal(t, "listed revokedAt", k.RevokedAt, l.revokedK2.RevokedAt)
		case k1.ID:
			harness.Equal(t, "listed replacedById", k.ReplacedByID, (*string)(nil))
		}
	}
	harness.Equal(t, "the seed key", keyRow(t, a.Tenant.KeyID), l.seedKey)
}

// revokedKeyIsRejected checks that whoami writes nothing for a revoked key and that ingestion records the rejection.
func (l *lifecycle) revokedKeyIsRejected() {
	t := l.t
	assertUnauthenticated(t, l.f.whoami(t, l.k2.Secret))
	if !keyRow(t, l.k2.ID).IsNull("last_rejected_at") {
		t.Error("whoami recorded a rejection")
	}
	usedBefore := keyRow(t, l.k2.ID)["last_used_at"]
	assertUnauthenticated(t, l.post(l.k2.Secret))
	rejected := rejectedRow(t, l.k2.ID)
	harness.Equal(t, "reason", rejected.Str(t, "last_rejection_reason"), "revoked")
	harness.Equal(t, "last_used_at", rejected["last_used_at"], usedBefore)
	harness.Equal(t, "revoked_at", rejected["revoked_at"], l.k2Revoked["revoked_at"])
	for _, k := range l.f.list(t, l.owner, l.a) {
		if k.ID == l.k2.ID {
			harness.Equal(t, "listed reason", k.LastRejectionReason, ptr("revoked"))
			harness.AssertSameInstant(t, "lastRejectedAt", *k.LastRejectedAt, rejected.Time(t, "last_rejected_at"))
		}
	}
}

func ptr[T any](v T) *T { return &v }

// rejectedRow waits for the row of a key to record a rejection: it is written in the background.
func rejectedRow(t *testing.T, id string) harness.Doc {
	t.Helper()
	return harness.Eventually(t, 5*time.Second, func() (harness.Doc, bool) {
		row := keyRow(t, id)
		return row, !row.IsNull("last_rejected_at")
	})
}

// secondRevoke checks that revoking again is a 404 that changes nothing.
func (l *lifecycle) secondRevoke() {
	t, a := l.t, l.a
	snap := harness.SnapshotTenant(t, a.Tenant.TenantID)
	harness.AssertCode(t, l.f.revoke(t, l.owner, a, l.k2.ID), http.StatusNotFound, "NOT_FOUND")
	harness.AssertUnchanged(t, a.Tenant.TenantID, snap)
}

// rotateAgain checks that the old key is active again: it can be rotated.
func (l *lifecycle) rotateAgain() {
	t := l.t
	k3 := harness.OK[createdKey](t, l.f.rotate(t, l.owner, l.a, l.k1.ID, "third"))
	harness.Equal(t, "k1 replaced_by_id", keyRow(t, l.k1.ID).Str(t, "replaced_by_id"), k3.ID)
}

// revokedKeepsLink checks that revoking the old key of a pair, then the new one, leaves the link on the old one: the
// update of a revoke touches live rows only.
func (l *lifecycle) revokedKeepsLink() {
	t, a, f := l.t, l.a, l.f
	p1 := f.create(t, l.owner, a, "pair-old")
	p2 := harness.OK[createdKey](t, f.rotate(t, l.owner, a, p1.ID, "pair-new"))
	harness.OK[keyBody](t, f.revoke(t, l.owner, a, p1.ID))
	harness.Equal(t, "p1 replaced_by_id", keyRow(t, p1.ID).Str(t, "replaced_by_id"), p2.ID)
	harness.OK[keyBody](t, f.revoke(t, l.owner, a, p2.ID))
	harness.Equal(t, "p1 replaced_by_id", keyRow(t, p1.ID).Str(t, "replaced_by_id"), p2.ID)
}

// wrongSecret checks that a wrong secret of a unique prefix is attributed and that the next good use clears it at once.
func (l *lifecycle) wrongSecret() {
	t := l.t
	assertUnauthenticated(t, l.post(l.k1.Prefix+"_"+strings.Repeat("A", 43)))
	wrong := rejectedRow(t, l.k1.ID)
	harness.Equal(t, "reason", wrong.Str(t, "last_rejection_reason"), "wrong_secret")
	if r := l.post(l.k1.Secret); r.Status != http.StatusOK {
		t.Fatalf("traces with the good secret -> %d", r.Status)
	}
	recovered := keyRow(t, l.k1.ID)
	if recovered.Time(t, "last_used_at").Before(wrong.Time(t, "last_rejected_at")) {
		t.Error("the good use did not record last_used_at after the rejection")
	}
	harness.Equal(t, "hash", recovered.Str(t, "hash"), sha256Hex(l.k1.Secret))
	if !recovered.IsNull("revoked_at") {
		t.Error("the key is revoked")
	}
}

func (f *keySuite) lastEventAt(t *testing.T) {
	tenant := harness.SeedTenant(t, "whoami-event")
	if r := harness.PostTraces(t, f.s, tenant.Secret, harness.RecentSpan("agent")); r.Status != http.StatusOK {
		t.Fatalf("traces -> %d: %s", r.Status, r.Body)
	}
	newest := harness.ParseTime(t, harness.One[string](t, `select to_jsonb(received_at) #>> '{}' from evidence_event where environment_id = $1 order by seq desc limit 1`, tenant.EnvironmentID))
	w := harness.ParseWhoami(t, f.whoami(t, tenant.Secret))
	if w.LastEventAt == nil {
		t.Fatal("lastEventAt is null")
	}
	harness.AssertSameInstant(t, "lastEventAt", *w.LastEventAt, newest)
}

func (f *keySuite) trimsName(t *testing.T) {
	harness.Equal(t, "padded name", f.create(t, f.owner(), f.w.A, "   padded   ").Name, "padded")
	long := f.create(t, f.owner(), f.w.A, strings.Repeat("n", 80))
	harness.Equal(t, "stored 80 characters", keyRow(t, long.ID).Str(t, "name"), strings.Repeat("n", 80))
}
