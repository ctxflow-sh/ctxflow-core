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

func TestAPIKeys(t *testing.T) {
	k := newIngestKeys(t)
	t.Run("ingest key lifecycle: create, use, rotate, revoke", func(t *testing.T) {
		t.Run("walks the life of a key with response, database and read back at each step", k.walk)
		t.Run("reports the newest event of the environment as lastEventAt on /v1/whoami", k.lastEventAt)
		t.Run("trims the name and accepts exactly 80 characters", k.trimsName)
	})
	t.Run("roles on the key endpoints", func(t *testing.T) {
		k.roles(t)
		t.Run("answers 401 UNAUTHORIZED to a request without credentials and changes nothing", k.noCredentials)
	})
	t.Run("another organization's ids", func(t *testing.T) {
		k.otherOrganization(t)
		t.Run("limits a service key of one project to it: another project of the same organization is 404", k.limitedServiceKey)
		t.Run("answers 404 NOT_FOUND to a create on a soft-deleted environment and persists nothing", k.deletedEnvironment)
	})
	t.Run("invalid input", k.invalidInput)
	t.Run("a request the key cannot authenticate", k.unauthenticatedKeys)
}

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

// ingestKeys is what the tests of the key endpoints share: a server and a world of two organizations.
type ingestKeys struct {
	s *harness.Server
	w *harness.World
}

func newIngestKeys(t *testing.T) *ingestKeys {
	t.Helper()
	s := harness.StartServer(t)
	return &ingestKeys{s: s, w: harness.SeedWorld(t, s)}
}

// path is the key collection of the environment of org.
func (k *ingestKeys) path(org harness.WorldOrg) string {
	return "/api/v1/projects/" + org.Tenant.ProjectID + "/environments/" + org.Tenant.EnvironmentID + "/api-keys"
}

func (k *ingestKeys) call(t *testing.T, cred harness.Credential, method, path string, body any) harness.Resp {
	t.Helper()
	return harness.API(t, k.s, cred, method, path, body)
}

func (k *ingestKeys) list(t *testing.T, cred harness.Credential, org harness.WorldOrg) []keyBody {
	t.Helper()
	return harness.OK[[]keyBody](t, k.call(t, cred, http.MethodGet, k.path(org), nil))
}

// listed is the key with the id in the list of org, as owner; the test fails when the list does not show it.
func (k *ingestKeys) listed(t *testing.T, org harness.WorldOrg, id string) keyBody {
	t.Helper()
	return harness.Find(t, k.list(t, k.owner(), org), "key "+id, func(b keyBody) bool { return b.ID == id })
}

func (k *ingestKeys) create(t *testing.T, cred harness.Credential, org harness.WorldOrg, name string) createdKey {
	t.Helper()
	return harness.OK[createdKey](t, k.call(t, cred, http.MethodPost, k.path(org), map[string]any{"name": name}))
}

func (k *ingestKeys) rotate(t *testing.T, cred harness.Credential, org harness.WorldOrg, id, name string) harness.Resp {
	t.Helper()
	return k.call(t, cred, http.MethodPost, k.path(org)+"/"+id+"/rotate", map[string]any{"name": name})
}

func (k *ingestKeys) revoke(t *testing.T, cred harness.Credential, org harness.WorldOrg, id string) harness.Resp {
	t.Helper()
	return k.call(t, cred, http.MethodPost, k.path(org)+"/"+id+"/revoke", map[string]any{})
}

// owner is the session of the owner of organization A.
func (k *ingestKeys) owner() harness.Credential {
	return harness.Credential{Cookie: k.w.A.Cookies[harness.RoleOwner]}
}

// whoami calls GET /v1/whoami with an ingest key secret (none when empty).
func (k *ingestKeys) whoami(t *testing.T, secret string) harness.Resp {
	t.Helper()
	headers := map[string]string{}
	if secret != "" {
		headers["Authorization"] = "Bearer " + secret
	}
	return harness.Raw(t, k.s, http.MethodGet, "/v1/whoami", headers, nil)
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

// rejectedRow waits for the row of a key to record a rejection: it is written in the background.
func rejectedRow(t *testing.T, id string) harness.Doc {
	t.Helper()
	return harness.Eventually(t, 5*time.Second, func() (harness.Doc, bool) {
		row := keyRow(t, id)
		return row, !row.IsNull("last_rejected_at")
	})
}

// walkState is what the steps of the walk hand to each other.
type walkState struct {
	beforeB harness.TenantSnapshot
	seedKey harness.Doc
	k1, k2  createdKey
	// revokedK2 is the revoke answer of k2 and k2Revoked its row after it.
	revokedK2 keyBody
	k2Revoked harness.Doc
}

func (k *ingestKeys) walk(t *testing.T) {
	w := &walkState{beforeB: harness.SnapshotTenant(t, k.w.B.Tenant.TenantID), seedKey: keyRow(t, k.w.A.Tenant.KeyID)}
	k.stepCreate(t, w)
	k.useOnWhoami(t, w)
	k.useOnTraces(t, w)
	k.rotateKey(t, w)
	k.revokeKey(t, w)
	k.revokedKeyIsRejected(t, w)
	k.secondRevoke(t, w)
	k.rotateAgain(t, w)
	k.revokedKeepsLink(t)
	k.wrongSecret(t, w)
	harness.AssertUnchanged(t, k.w.B.Tenant.TenantID, w.beforeB)
}

// assertCreated checks a fresh key: the answer, the row and that the secret is stored nowhere.
func (k *ingestKeys) assertCreated(t *testing.T, key createdKey) {
	t.Helper()
	a := k.w.A
	if !secretShape.MatchString(key.Secret) || key.Prefix != key.Secret[:12] {
		t.Errorf("secret %q, prefix %q", key.Secret, key.Prefix)
	}
	harness.Equal(t, "fresh key", keyBody{ID: key.ID, Name: key.Name, Prefix: key.Prefix, CreatedAt: key.CreatedAt}, key.keyBody)
	row := keyRow(t, key.ID)
	for column, want := range map[string]string{
		"tenant_id": a.Tenant.TenantID, "project_id": a.Tenant.ProjectID, "environment_id": a.Tenant.EnvironmentID,
		"name": key.Name, "prefix": key.Prefix, "hash": sha256Hex(key.Secret),
	} {
		harness.Equal(t, "column "+column, row.Str(t, column), want)
	}
	for _, column := range []string{"last_used_at", "revoked_at", "last_rejected_at", "last_rejection_reason", "replaced_by_id"} {
		if !row.IsNull(column) {
			t.Errorf("column %s = %v, want NULL", column, row[column])
		}
	}
	harness.AssertISO(t, "createdAt", key.CreatedAt, row.Time(t, "created_at"))
	if strings.Contains(harness.JSON(t, row), key.Secret) {
		t.Error("the secret is stored in the row")
	}
}

func (k *ingestKeys) stepCreate(t *testing.T, w *walkState) {
	a := k.w.A
	env := harness.RowDoc(t, "environment", a.Tenant.EnvironmentID)
	countBefore := keyCount(t, a.Tenant.EnvironmentID)

	w.k1 = k.createKey(t, "  first  ")
	harness.Equal(t, "name", w.k1.Name, "first")
	k.assertCreated(t, w.k1)
	harness.Equal(t, "created_by", keyRow(t, w.k1.ID).Str(t, "created_by"), a.UserIDs[harness.RoleOwner])
	harness.Equal(t, "key count", keyCount(t, a.Tenant.EnvironmentID), countBefore+1)
	harness.Equal(t, "the seed key", keyRow(t, a.Tenant.KeyID), w.seedKey)
	harness.Equal(t, "the environment", harness.RowDoc(t, "environment", a.Tenant.EnvironmentID), env)
	harness.AssertUnchanged(t, k.w.B.Tenant.TenantID, w.beforeB)

	resp := k.call(t, k.owner(), http.MethodGet, k.path(a), nil)
	list := harness.OK[[]keyBody](t, resp)
	harness.Equal(t, "first listed key", harness.First(t, list, "key list"), w.k1.keyBody)
	if body := string(resp.Body); strings.Contains(body, w.k1.Secret) || strings.Contains(body, sha256Hex(w.k1.Secret)) {
		t.Error("the list shows the secret or the hash")
	}
}

// createKey creates a key in the environment of A as its owner.
func (k *ingestKeys) createKey(t *testing.T, name string) createdKey {
	t.Helper()
	return k.create(t, k.owner(), k.w.A, name)
}

func (k *ingestKeys) useOnWhoami(t *testing.T, w *walkState) {
	r := k.whoami(t, w.k1.Secret)
	if r.Status != http.StatusOK || !strings.Contains(r.Header.Get("Cache-Control"), "no-store") {
		t.Fatalf("whoami -> %d, cache-control %q", r.Status, r.Header.Get("Cache-Control"))
	}
	who := harness.ParseWhoami(t, r)
	harness.Equal(t, "whoami", [4]any{who.Project.Name, who.Environment.Name, who.Environment.Kind, who.LastEventAt == nil},
		[4]any{"world-a", "prod", "production", true})
	if !keyRow(t, w.k1.ID).IsNull("last_used_at") {
		t.Error("whoami touched last_used_at")
	}
}

func (k *ingestKeys) post(t *testing.T, secret string) harness.Resp {
	t.Helper()
	return harness.PostTraces(t, k.s, secret, emptyBatch)
}

// useOnTraces checks that last_used_at is set by the first use and written at most once a minute.
func (k *ingestKeys) useOnTraces(t *testing.T, w *walkState) {
	harness.Equal(t, "first use", k.post(t, w.k1.Secret).Status, http.StatusOK)
	used := keyRow(t, w.k1.ID)
	if used.IsNull("last_used_at") {
		t.Fatal("last_used_at not set")
	}
	harness.Equal(t, "second use", k.post(t, w.k1.Secret).Status, http.StatusOK)
	harness.Equal(t, "last_used_at after a second use", keyRow(t, w.k1.ID)["last_used_at"], used["last_used_at"])
	listed := k.listed(t, k.w.A, w.k1.ID)
	harness.AssertISO(t, "lastUsedAt", harness.Deref(t, listed.LastUsedAt, "lastUsedAt"), used.Time(t, "last_used_at"))
}

func (k *ingestKeys) rotateKey(t *testing.T, w *walkState) {
	a := k.w.A
	oldBefore := keyRow(t, w.k1.ID)
	w.k2 = harness.OK[createdKey](t, k.rotate(t, harness.Credential{Cookie: a.Cookies[harness.RoleAdmin]}, a, w.k1.ID, "second"))
	if w.k2.Name != "second" || w.k2.ReplacedByID != nil || w.k2.ID == w.k1.ID {
		t.Errorf("rotated key %+v", w.k2)
	}
	k.assertCreated(t, w.k2)
	harness.Equal(t, "created_by", keyRow(t, w.k2.ID).Str(t, "created_by"), a.UserIDs[harness.RoleAdmin])
	harness.Equal(t, "the old key", keyRow(t, w.k1.ID), oldBefore.With("replaced_by_id", w.k2.ID))
	list := k.list(t, k.owner(), a)
	harness.Equal(t, "first listed key", harness.First(t, list, "key list"), w.k2.keyBody)
	old := harness.Find(t, list, "the old key", func(b keyBody) bool { return b.ID == w.k1.ID })
	harness.Equal(t, "old key replacedById", harness.Deref(t, old.ReplacedByID, "replacedById"), w.k2.ID)
	harness.Equal(t, "old key revokedAt", old.RevokedAt, (*string)(nil))
	// the old key keeps working
	for _, key := range []createdKey{w.k1, w.k2} {
		harness.Equal(t, "traces with "+key.Name, k.post(t, key.Secret).Status, http.StatusOK)
	}
	// an already replaced key cannot be rotated again: 409, nothing changed
	before := harness.SnapshotWorld(t, k.w)
	harness.AssertCode(t, k.rotate(t, k.owner(), a, w.k1.ID, "third"), http.StatusConflict, "CONFLICT")
	before.AssertUnchanged(t, k.w)
}

// revokeKey revokes the replacement: the old key is unlinked and can be rotated again.
func (k *ingestKeys) revokeKey(t *testing.T, w *walkState) {
	a := k.w.A
	before := keyRow(t, w.k2.ID)
	w.revokedK2 = harness.OK[keyBody](t, k.revoke(t, harness.Credential{Cookie: a.Cookies[harness.RoleMember]}, a, w.k2.ID))
	if w.revokedK2.ID != w.k2.ID || w.revokedK2.ReplacedByID != nil {
		t.Fatalf("revoke answer %+v", w.revokedK2)
	}
	revokedAt := harness.Deref(t, w.revokedK2.RevokedAt, "revokedAt")
	w.k2Revoked = keyRow(t, w.k2.ID)
	harness.AssertISO(t, "revokedAt", revokedAt, w.k2Revoked.Time(t, "revoked_at"))
	harness.Equal(t, "the revoked row", w.k2Revoked.With("revoked_at", nil), before.With("revoked_at", nil))
	old := keyRow(t, w.k1.ID)
	if !old.IsNull("replaced_by_id") || !old.IsNull("revoked_at") {
		t.Errorf("the old key is still linked: %v", old)
	}
	harness.Equal(t, "listed revokedAt", harness.Deref(t, k.listed(t, a, w.k2.ID).RevokedAt, "listed revokedAt"), revokedAt)
	harness.Equal(t, "listed replacedById", k.listed(t, a, w.k1.ID).ReplacedByID, (*string)(nil))
	harness.Equal(t, "the seed key", keyRow(t, a.Tenant.KeyID), w.seedKey)
}

// revokedKeyIsRejected checks that whoami writes nothing for a revoked key and that ingestion records the rejection.
func (k *ingestKeys) revokedKeyIsRejected(t *testing.T, w *walkState) {
	assertUnauthenticated(t, k.whoami(t, w.k2.Secret))
	if !keyRow(t, w.k2.ID).IsNull("last_rejected_at") {
		t.Error("whoami recorded a rejection")
	}
	usedBefore := keyRow(t, w.k2.ID)["last_used_at"]
	assertUnauthenticated(t, k.post(t, w.k2.Secret))
	rejected := rejectedRow(t, w.k2.ID)
	harness.Equal(t, "reason", rejected.Str(t, "last_rejection_reason"), "revoked")
	harness.Equal(t, "last_used_at", rejected["last_used_at"], usedBefore)
	harness.Equal(t, "revoked_at", rejected["revoked_at"], w.k2Revoked["revoked_at"])
	listed := k.listed(t, k.w.A, w.k2.ID)
	harness.Equal(t, "listed reason", harness.Deref(t, listed.LastRejectionReason, "lastRejectionReason"), "revoked")
	harness.AssertISO(t, "lastRejectedAt", harness.Deref(t, listed.LastRejectedAt, "lastRejectedAt"), rejected.Time(t, "last_rejected_at"))
}

// secondRevoke checks that revoking again is a 404 that changes nothing.
func (k *ingestKeys) secondRevoke(t *testing.T, w *walkState) {
	a := k.w.A
	snap := harness.SnapshotTenant(t, a.Tenant.TenantID)
	harness.AssertCode(t, k.revoke(t, k.owner(), a, w.k2.ID), http.StatusNotFound, "NOT_FOUND")
	harness.AssertUnchanged(t, a.Tenant.TenantID, snap)
}

// rotateAgain checks that the old key is active again: it can be rotated.
func (k *ingestKeys) rotateAgain(t *testing.T, w *walkState) {
	k3 := harness.OK[createdKey](t, k.rotate(t, k.owner(), k.w.A, w.k1.ID, "third"))
	harness.Equal(t, "k1 replaced_by_id", keyRow(t, w.k1.ID).Str(t, "replaced_by_id"), k3.ID)
}

// revokedKeepsLink checks that revoking the old key of a pair, then the new one, leaves the link on the old one: the
// update of a revoke touches live rows only.
func (k *ingestKeys) revokedKeepsLink(t *testing.T) {
	a := k.w.A
	p1 := k.createKey(t, "pair-old")
	p2 := harness.OK[createdKey](t, k.rotate(t, k.owner(), a, p1.ID, "pair-new"))
	harness.OK[keyBody](t, k.revoke(t, k.owner(), a, p1.ID))
	harness.Equal(t, "p1 replaced_by_id", keyRow(t, p1.ID).Str(t, "replaced_by_id"), p2.ID)
	harness.OK[keyBody](t, k.revoke(t, k.owner(), a, p2.ID))
	harness.Equal(t, "p1 replaced_by_id", keyRow(t, p1.ID).Str(t, "replaced_by_id"), p2.ID)
}

// wrongSecret checks that a wrong secret of a unique prefix is attributed and that the next good use clears it at once.
func (k *ingestKeys) wrongSecret(t *testing.T, w *walkState) {
	assertUnauthenticated(t, k.post(t, w.k1.Prefix+"_"+strings.Repeat("A", 43)))
	wrong := rejectedRow(t, w.k1.ID)
	harness.Equal(t, "reason", wrong.Str(t, "last_rejection_reason"), "wrong_secret")
	harness.Equal(t, "the good secret", k.post(t, w.k1.Secret).Status, http.StatusOK)
	recovered := keyRow(t, w.k1.ID)
	if recovered.Time(t, "last_used_at").Before(wrong.Time(t, "last_rejected_at")) {
		t.Error("the good use did not record last_used_at after the rejection")
	}
	harness.Equal(t, "hash", recovered.Str(t, "hash"), sha256Hex(w.k1.Secret))
	if !recovered.IsNull("revoked_at") {
		t.Error("the key is revoked")
	}
}

func (k *ingestKeys) lastEventAt(t *testing.T) {
	tenant := harness.SeedTenant(t, "whoami-event")
	harness.IngestOK(t, k.s, tenant.Secret, harness.RecentSpan("agent"))
	newest := harness.ParseTime(t, harness.One[string](t, `select to_jsonb(received_at) #>> '{}' from evidence_event where environment_id = $1 order by seq desc limit 1`, tenant.EnvironmentID))
	w := harness.ParseWhoami(t, k.whoami(t, tenant.Secret))
	if w.LastEventAt == nil {
		t.Fatal("lastEventAt is null")
	}
	harness.AssertSameInstant(t, "lastEventAt", *w.LastEventAt, newest)
}

func (k *ingestKeys) trimsName(t *testing.T) {
	harness.Equal(t, "padded name", k.create(t, k.owner(), k.w.A, "   padded   ").Name, "padded")
	long := k.create(t, k.owner(), k.w.A, strings.Repeat("n", 80))
	harness.Equal(t, "stored 80 characters", keyRow(t, long.ID).Str(t, "name"), strings.Repeat("n", 80))
}
