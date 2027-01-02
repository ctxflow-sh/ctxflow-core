//go:build integration

package audit

import (
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The features that license the recording, written by hand from the specification.
const (
	featureRecord = "audit_record"
	featureLog    = "audit_log"

	adminEmail = "audit-instance-admin@example.test"
	api        = "/api/v1"
	authOrg    = api + "/auth/organization"
	orgAPI     = api + "/organization"
	day        = 24 * time.Hour
)

// licensing is a server that accepts the certs of its own key, with the background jobs off.
type licensing struct {
	s          *harness.Server
	key        harness.CertKey
	admin      harness.Credential
	instanceID string
}

// newLicensing starts a server on a database with no license at all.
func newLicensing(t *testing.T, opts ...harness.ServerOption) *licensing {
	t.Helper()
	harness.ResetLicenses(t)
	l := &licensing{key: harness.NewCertKey(t)}
	l.s = harness.StartServer(t, append([]harness.ServerOption{
		harness.WithTrustedKeys(l.key.Trusted()),
		harness.WithEnv("CTXFLOW_LICENSE_CACHE_SECONDS", "0"),
		harness.WithEnv("CTXFLOW_ENTITLEMENTS_CACHE_SECONDS", "0"),
		harness.WithEnv("CTXFLOW_INSTANCE_ADMINS", adminEmail),
		harness.WithEnv("CTXFLOW_JOBS", "off"),
		harness.WithEnv("CTXFLOW_TRUSTED_IP_HEADER", "x-test-client-ip"),
	}, opts...)...)
	home := harness.SeedTenant(t, "audit-instance")
	l.admin = harness.Credential{Cookie: harness.SeedMember(t, home, harness.MemberOpts{Email: adminEmail}).Cookie}
	l.instanceID = harness.GetJSON[struct{ InstanceID string }](t, l.s, l.admin, api+"/license").InstanceID
	return l
}

// cert signs a cert of this instance; over replaces fields of the payload.
func (l *licensing) cert(features []string, over map[string]any) string {
	now := time.Now()
	payload := map[string]any{
		"v": 1, "license_id": "lic_audit", "scope": "instance", "instance_id": l.instanceID, "plan": "paid",
		"features": features, "limits": map[string]any{},
		"iat": now.Add(-100 * time.Second).Unix(), "exp": now.Add(10 * day).Unix(), "sub_end": now.Add(300 * day).Unix(),
	}
	maps.Copy(payload, over)
	return l.key.Sign(payload)
}

// instanceCert installs an instance cert: every organization of the instance has its features (the Cloud case).
func (l *licensing) instanceCert(t *testing.T, features ...string) {
	t.Helper()
	harness.API(t, l.s, l.admin, http.MethodPost, api+"/license/cert",
		map[string]any{"cert": l.cert(features, nil)}).RequireStatus(t, http.StatusOK)
}

// orgCert installs the org cert of one organization (the Team case).
func (l *licensing) orgCert(t *testing.T, orgID string, limits map[string]any, features ...string) {
	t.Helper()
	cert := l.cert(features, map[string]any{"scope": "org", "org_id": orgID, "license_id": "lic_" + orgID, "limits": limits})
	harness.PushOrgCert(t, l.s, cert).RequireStatus(t, http.StatusOK)
}

// event is a row of audit_event.
type event struct {
	ID            string    `db:"id"`
	TenantID      string    `db:"tenant_id"`
	ProjectID     *string   `db:"project_id"`
	EnvironmentID *string   `db:"environment_id"`
	OccurredAt    time.Time `db:"occurred_at"`
	ActorKind     string    `db:"actor_kind"`
	ActorID       *string   `db:"actor_id"`
	ActorLabel    *string   `db:"actor_label"`
	Action        string    `db:"action"`
	TargetType    string    `db:"target_type"`
	TargetID      string    `db:"target_id"`
	TargetLabel   *string   `db:"target_label"`
	Changes       string    `db:"changes"`
}

// events are the audit rows of a tenant, the oldest first.
func events(t testing.TB, tenantID string) []event {
	t.Helper()
	return harness.Rows[event](t, `select id, tenant_id, project_id, environment_id, occurred_at, actor_kind, actor_id,
		actor_label, action, target_type, target_id, target_label,
		changes::text as changes
		from audit_event where tenant_id = $1 order by occurred_at, id`, tenantID)
}

// actor is who a row must name.
type actor struct{ kind, id, label string }

// userActor is a signed-in user: their id and their email.
func userActor(t testing.TB, userID string) actor {
	t.Helper()
	return actor{"user", userID, harness.One[string](t, `select email from "user" where id = $1`, userID)}
}

// call is one mutation of an organization and the credential that makes it. reader, when set, is a member who reads
// each recorded row back through the API; the server then needs audit_log.
type call struct {
	s      *harness.Server
	tenant string
	cred   harness.Credential
	reader harness.Credential
}

// record runs one mutation, requires a 2xx answer and exactly one new audit row (AC-1), and returns both.
func (c call) record(t *testing.T, method, path string, body any) (harness.Resp, event) {
	t.Helper()
	before := harness.Pluck(events(t, c.tenant), func(e event) string { return e.ID })
	start := time.Now().Add(-time.Minute)
	r := harness.APIWithHeaders(t, c.s, c.cred, harness.FromNewClient(9), method, path, body)
	if r.Status/100 != 2 {
		t.Fatalf("%s %s -> %d: %s", method, path, r.Status, r.Body)
	}
	added := harness.Select(events(t, c.tenant), func(e event) bool { return !slices.Contains(before, e.ID) })
	if len(added) != 1 {
		t.Fatalf("%s %s: %d new audit rows, want 1: %+v", method, path, len(added), added)
	}
	if got := added[0].OccurredAt; got.Before(start) || got.After(time.Now().Add(time.Minute)) {
		t.Errorf("%s %s: occurred_at %s is not the time of the call", method, path, got)
	}
	if c.reader != (harness.Credential{}) {
		c.readBack(t, added[0])
	}
	return r, added[0]
}

// diff is a change of one value that the changes of a row must hold; the name of the field is not in the contract.
type diff struct{ from, to any }

// want is what a row must say. An empty project or env is NULL. targets lists the accepted target ids; none means any
// id that is not empty. labels lists the accepted human names of the target at the time (a rename accepts both); none
// means the label is not asserted. secrets are the fields whose values must read "changed".
type want struct {
	action       string
	actor        actor
	project, env string
	targets      []string
	labels       []string
	secrets      []string
	diffs        []diff
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func check(t *testing.T, tenantID string, e event, w want) {
	t.Helper()
	harness.Equal(t, w.action+": action, tenant, project, environment",
		[4]string{e.Action, e.TenantID, str(e.ProjectID), str(e.EnvironmentID)},
		[4]string{w.action, tenantID, w.project, w.env})
	harness.Equal(t, w.action+": actor", actor{e.ActorKind, str(e.ActorID), str(e.ActorLabel)}, w.actor)
	noun, _, _ := strings.Cut(w.action, ".")
	harness.Equal(t, w.action+": target type", e.TargetType, noun)
	if e.TargetID == "" {
		t.Errorf("%s: empty target id", w.action)
	}
	if len(w.labels) > 0 && !slices.Contains(w.labels, str(e.TargetLabel)) {
		t.Errorf("%s: target label %q, want one of %v", w.action, str(e.TargetLabel), w.labels)
	}
	if len(w.targets) > 0 && !slices.Contains(w.targets, e.TargetID) {
		t.Errorf("%s: target id %q, want one of %v", w.action, e.TargetID, w.targets)
	}
	checkChanges(t, w, e.Changes)
	assertChanged(t, e, w.secrets...)
}

// assertChanged checks that each of these fields, secret or never stored, changed without its value: every side of its
// {"from","to"} entry is "changed". A create has "to"; any other action of these fields has both.
func assertChanged(t *testing.T, e event, fields ...string) {
	t.Helper()
	changes := map[string]any{}
	harness.DecodeJSON(t, e.Changes, &changes)
	want := map[string]any{"from": "changed", "to": "changed"}
	if strings.HasSuffix(e.Action, ".created") {
		delete(want, "from")
	}
	for _, field := range fields {
		if !reflect.DeepEqual(changes[field], any(want)) {
			t.Errorf("%s: field %s of changes %s, want %v", e.Action, field, e.Changes, want)
		}
	}
}

// checkChanges: changes holds {"field": {"from": x, "to": y}} for the changed fields only; a create has only "to", a
// delete only "from"; the values of a secret read "changed".
func checkChanges(t *testing.T, w want, text string) {
	t.Helper()
	changes := map[string]any{}
	harness.DecodeJSON(t, text, &changes)
	for field, value := range changes {
		checkChange(t, w.action, field, value)
	}
	for _, d := range w.diffs {
		if !hasDiff(changes, d) {
			t.Errorf("%s: changes %s hold no field from %v to %v", w.action, text, d.from, d.to)
		}
	}
}

func checkChange(t *testing.T, action, field string, value any) {
	t.Helper()
	if value == "changed" {
		return
	}
	entry, ok := value.(map[string]any)
	if !ok {
		t.Errorf("%s: field %s is %v, want {from,to} or \"changed\"", action, field, value)
		return
	}
	from, hasFrom := entry["from"]
	to, hasTo := entry["to"]
	known := 0
	if hasFrom {
		known++
	}
	if hasTo {
		known++
	}
	_, verb, _ := strings.Cut(action, ".")
	switch {
	case known == 0 || known != len(entry):
		t.Errorf("%s: field %s has keys other than from and to: %v", action, field, entry)
	case verb == "created" && hasFrom:
		t.Errorf("%s: field %s of a create has a from: %v", action, field, entry)
	case (verb == "deleted" || verb == "removed" || verb == "left") && hasTo:
		t.Errorf("%s: field %s of a delete has a to: %v", action, field, entry)
	case hasFrom && hasTo && from != "changed" && reflect.DeepEqual(from, to):
		t.Errorf("%s: field %s did not change: %v", action, field, entry)
	}
}

func hasDiff(changes map[string]any, d diff) bool {
	for _, value := range changes {
		entry, ok := value.(map[string]any)
		if ok && reflect.DeepEqual(entry["from"], d.from) && reflect.DeepEqual(entry["to"], d.to) {
			return true
		}
	}
	return false
}

// named is what a read back compares of most objects.
type named struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// listed GETs a list and returns its item with this id.
func listed[T any](t *testing.T, c call, path, id string, idOfItem func(T) string) T {
	t.Helper()
	return harness.Find(t, harness.OK[[]T](t, harness.Get(t, c.s, c.cred, path)), id+" in "+path,
		func(item T) bool { return idOfItem(item) == id })
}

func namedIn(t *testing.T, c call, path, id string) string {
	t.Helper()
	return listed(t, c, path, id, func(n named) string { return n.ID }).Name
}

// assertAbsent checks that a list no longer holds the id.
func assertAbsent(t *testing.T, c call, path, id string) {
	t.Helper()
	items := harness.OK[[]named](t, harness.Get(t, c.s, c.cred, path))
	harness.AssertLacks(t, path, harness.Pluck(items, func(n named) string { return n.ID }), id)
}

// providerKey is a made-up LLM provider key.
func providerKey(name string) string { return "sk-" + name }
