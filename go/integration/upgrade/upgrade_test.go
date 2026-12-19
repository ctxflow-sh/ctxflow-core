//go:build upgrade

// Package upgrade tests the upgrade of a database WITH DATA from the image of the previous release to the image under
// test, as an operator does: the old image (roles, migrate, serve), data through the HTTP API, the old container stopped,
// the current image migrates (`ctxflow migrate`, then serve), the projection rebuilt, then the public read API, the
// ledger chain, the API keys and the session compared with what the old server held (and the figures in
// tests/fixtures/agent-traces/expected.json).
//
// It needs Docker and two local images, so it is not part of `make -C go integration`; run it with `make -C go upgrade`.
// CTXFLOW_UPGRADE_FROM_IMAGE names the previous release and CTXFLOW_UPGRADE_TO_IMAGE the image under test (both required,
// both in the local image store; they may be the same image: a same-version upgrade keeps the data and has nothing to
// migrate). CTXFLOW_UPGRADE_RUN_ID prefixes the names of the containers and the network, so a CI step can remove what a
// killed run left.
package upgrade

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// otherTag is a projection tag no release has: it marks every chain as written by another projection version.
const otherTag = "span-projection@upgrade-test"

// appURL is the public URL of the app (CTXFLOW_BASE_URL): the containers publish on a port Docker picks, so the test
// sends it as Origin.
const appURL = "http://localhost:3000"

const authSecret = "upgrade-test-secret-0123456789abcdef0123"

// Where each release takes the request of a sign-in link.
const (
	oldLinkPath = "/api/auth/sign-in/magic-link"
	newLinkPath = "/api/v1/auth/sign-in/magic-link"
)

// probeTimeout is the time a probe of the previous release may take: an image that has all it needs starts to serve.
const probeTimeout = 15 * time.Second

// fixtures are the agent-traces fixtures, one environment each.
var fixtures = []string{"ctxobs", "ctxobs_sql", "ctxobs_unst"}

// tables are the tables the old server wrote outside the ledger: they must survive the upgrade untouched.
var tables = []string{`"user"`, "session", "organization", "member", "project", "environment", "api_key"}

var (
	mustBeSet     = regexp.MustCompile(`([A-Z][A-Z0-9_]*) must be set`)
	sessionCookie = regexp.MustCompile(`^(?:__Secure-)?[\w.-]*session_token=`)
	linkPattern   = regexp.MustCompile(`https?://[^\s"\\]+`)
)

// environment is one environment of the old server: its id and the API key it was ingested with.
type environment struct {
	id  string
	key string
}

// snapshot is what the old server left, taken before the upgrade.
type snapshot struct {
	counts map[string]int
	heads  map[string]string
}

// upgrade holds the state the steps hand to each other.
type upgrade struct {
	stack    *dockerStack
	from, to string
	expected expectedFigures
	cookie   string
	email    string
	project  string
	envs     map[string]environment
	before   snapshot
	current  coreContainer
}

// TestUpgrade runs the steps of the upgrade in order; they depend on each other, so the first failure stops the run.
func TestUpgrade(t *testing.T) {
	u := &upgrade{
		stack:    newDockerStack(),
		from:     os.Getenv("CTXFLOW_UPGRADE_FROM_IMAGE"),
		to:       os.Getenv("CTXFLOW_UPGRADE_TO_IMAGE"),
		expected: readExpected(t),
		envs:     map[string]environment{},
	}
	if u.to == "" {
		t.Fatal("CTXFLOW_UPGRADE_TO_IMAGE is not set: name the image to upgrade to (a local tag, built with `docker build -t ctxflow-core:local .`).")
	}
	if u.from == "" {
		t.Fatal("CTXFLOW_UPGRADE_FROM_IMAGE is not set: name the image of the previous release.")
	}
	requireImage(t, "CTXFLOW_UPGRADE_FROM_IMAGE", u.from)
	requireImage(t, "CTXFLOW_UPGRADE_TO_IMAGE", u.to)
	t.Cleanup(func() { u.stack.down(t) })
	u.stack.up(t)

	steps := []struct {
		name string
		run  func(*testing.T)
	}{
		{"starts the previous release on an empty database", u.startsPreviousRelease},
		{"creates an organization, a project and API keys through the HTTP API", u.createsProjectAndKeys},
		{"ingests the agent-traces fixtures by OTLP/HTTP", u.ingestsFixtures},
		{"holds every ledger span of the fixtures before the upgrade", u.holdsLedgerSpans},
		{"records what the old server holds", u.recordsOldServer},
		{"marks every chain as projected by another version", u.marksChains},
		{"upgrades: the current image migrates the database and has nothing left to apply", u.upgrades},
		{"keeps every row of the old server and the head of every ledger chain", u.keepsRows},
		{"keeps every ledger span through the upgrade", u.holdsLedgerSpans},
		{"rebuilds until no chain is pending", u.rebuilds},
	}
	for _, name := range fixtures {
		steps = append(steps, struct {
			name string
			run  func(*testing.T)
		}{name + ": the read API matches the reference", func(t *testing.T) { u.readAPIMatches(t, name) }})
	}
	steps = append(steps, []struct {
		name string
		run  func(*testing.T)
	}{
		{"keeps the old API key working", u.keepsAPIKey},
		{"the ledger chain of every environment verifies", u.chainsVerify},
		{"reads the organization and the user of the signed-in session", u.readsSession},
		{"ingests a new span after the upgrade and the chain still verifies", u.ingestsAfterUpgrade},
		{"a second start of the current image applies nothing and is healthy", u.secondStart},
	}...)
	for _, step := range steps {
		if !t.Run(step.name, step.run) {
			u.reportLogs(t)
			t.FailNow()
		}
	}
}

// reportLogs prints the log of every container of the run, after a failed step.
func (u *upgrade) reportLogs(t *testing.T) {
	t.Helper()
	u.stack.snapshotLogs(t)
	for _, name := range u.stack.names {
		log := u.stack.logs[name]
		t.Logf("----- log of %s -----\n%s\n-----", name, log[max(0, len(log)-8000):])
	}
}

// serverEnv is the environment an operator of the compose kit has (deploy/docker-compose.yml: `auto` mode needs the
// owner URL), plus open sign-up for the test user.
func (u *upgrade) serverEnv() map[string]string {
	return map[string]string{
		"CTXFLOW_DATABASE_URL":           u.stack.url(appRole),
		"CTXFLOW_DATABASE_MIGRATION_URL": u.ownerURL(),
		"CTXFLOW_AUTH_SECRET":            authSecret,
		"CTXFLOW_BASE_URL":               appURL,
		"CTXFLOW_MAIL_TRANSPORT":         "log",
		"CTXFLOW_AUTH_METHODS":           "magic-link",
		"CTXFLOW_SIGNUP":                 "open",
	}
}

func (u *upgrade) ownerURL() string { return u.stack.url(ownerRole) }

// previousReleaseEnv is the environment of the previous release, which names its two auth variables differently. The
// image says which variables it misses when it starts (some images say all of them at once, some only the first): each
// probe adds what the last one reported, until a probe reports nothing or the bound is reached.
func (u *upgrade) previousReleaseEnv(t *testing.T) map[string]string {
	t.Helper()
	found := map[string]string{}
	withFound := func(extra map[string]string) map[string]string {
		env := u.serverEnv()
		maps.Copy(env, found)
		maps.Copy(env, extra)
		return env
	}
	for range 6 {
		probe := u.stack.run(t, u.from, []string{"serve"}, withFound(map[string]string{"CTXFLOW_UPGRADE_MODE": "schema-manual"}), probeTimeout)
		missing := 0
		for _, m := range mustBeSet.FindAllStringSubmatch(probe.output, -1) {
			if _, known := found[m[1]]; known {
				continue
			}
			missing++
			found[m[1]] = authSecret
			if strings.HasSuffix(m[1], "_URL") {
				found[m[1]] = appURL
			}
		}
		if missing == 0 {
			return withFound(nil)
		}
	}
	t.Fatal("the previous release still misses variables after 6 probes")
	return nil
}

// server is the harness view of a container: the harness only needs its base URL.
func (c coreContainer) server() *harness.Server { return &harness.Server{BaseURL: c.baseURL} }

// call sends a request to the current container as the signed-in user (no cookie before sign-in), with the Origin of the
// app (the server checks it against CTXFLOW_BASE_URL).
func (u *upgrade) call(t *testing.T, c coreContainer, method, path string, body any) harness.Resp {
	t.Helper()
	cred := harness.Credential{Cookie: u.cookie, Anonymous: u.cookie == ""}
	return harness.APIWithHeaders(t, c.server(), cred, map[string]string{"Origin": appURL}, method, path, body)
}

// loggedMagicLink is the sign-in link that the log transport wrote for email, once it shows in the container log.
func (u *upgrade) loggedMagicLink(t *testing.T, container, email string) string {
	t.Helper()
	marker := "mail: to " + email + ": Your ctxflow sign-in link"
	for range 100 {
		for line := range strings.SplitSeq(u.stack.logOf(t, container), "\n") {
			if link := linkPattern.FindString(line); strings.Contains(line, marker) && link != "" {
				return link
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("no sign-in link was logged for %s", email)
	return ""
}

// signUp signs a user in by email link (open sign-up) and returns the session Cookie header.
func (u *upgrade) signUp(t *testing.T, c coreContainer, email, path string) string {
	t.Helper()
	u.cookie = ""
	if asked := u.call(t, c, http.MethodPost, path, map[string]string{"email": email}); asked.Status != http.StatusOK {
		t.Fatalf("POST %s -> %d: %s", path, asked.Status, asked.Body)
	}
	// The link names the public URL of the app; the container is on another port.
	link := strings.Replace(u.loggedMagicLink(t, c.name, email), appURL, c.baseURL, 1)
	var session []string
	for _, setCookie := range harness.GetNoFollow(t, link, nil).Header.Values("Set-Cookie") {
		if pair, _, _ := strings.Cut(setCookie, ";"); sessionCookie.MatchString(pair) {
			session = append(session, pair)
		}
	}
	if len(session) != 1 {
		t.Fatalf("the sign-in link set %d session cookies, want 1: %v", len(session), session)
	}
	return strings.Join(session, "; ")
}

// okJSON requires status 200 and decodes the body into a T, with no contract check: the old server is another release.
func okJSON[T any](t *testing.T, r harness.Resp) T {
	t.Helper()
	return harness.Decode[T](t, r.RequireStatus(t, http.StatusOK))
}

// migrationCount is the number of migrations goose records as applied (the baseline counts as one).
func (u *upgrade) migrationCount(t *testing.T) int {
	t.Helper()
	return atoi(t, u.stack.psql(t, "select count(*) from goose_db_version where is_applied and version_id > 0"))
}

// tableCounts is the row count of each table of tables.
func (u *upgrade) tableCounts(t *testing.T) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for _, table := range tables {
		counts[table] = atoi(t, u.stack.psql(t, "select count(*) from "+table))
	}
	return counts
}

// chainHead is the head of the ledger chain of an environment: its last seq and hash.
func (u *upgrade) chainHead(t *testing.T, envID string) string {
	t.Helper()
	return strings.TrimSpace(u.stack.psql(t, fmt.Sprintf(
		"select seq || ':' || hash from evidence_event where environment_id = '%s' order by seq desc limit 1", envID)))
}

// holdsLedgerSpans checks that the ledger holds the spans of the agent-traces fixtures.
func (u *upgrade) holdsLedgerSpans(t *testing.T) {
	for _, name := range fixtures {
		got := strings.TrimSpace(u.stack.psql(t, fmt.Sprintf(
			"select count(*) from evidence_event where environment_id = '%s' and kind = 'span'", u.envs[name].id)))
		harness.Equal(t, name+" ledger spans", got, strconv.Itoa(u.expected.Fixtures[name].Spans))
	}
}

func (u *upgrade) startsPreviousRelease(t *testing.T) {
	if roles := u.stack.bootstrapRoles(t, u.from); roles.status != 0 {
		t.Fatalf("bootstrap-roles -> %d: %s", roles.status, roles.output)
	}
	migrate := u.stack.run(t, u.from, []string{"migrate"}, map[string]string{"CTXFLOW_DATABASE_MIGRATION_URL": u.ownerURL()}, 0)
	if migrate.status != 0 {
		t.Fatalf("migrate -> %d: %s", migrate.status, migrate.output)
	}
	u.current = u.stack.serve(t, "old", u.from, u.previousReleaseEnv(t), 300*time.Second)
}

func (u *upgrade) createsProjectAndKeys(t *testing.T) {
	u.email = "upgrade-" + uuid.NewString() + "@example.test"
	u.cookie = u.signUp(t, u.current, u.email, oldLinkPath)
	org := u.call(t, u.current, http.MethodPost, "/api/auth/organization/create",
		map[string]string{"name": "Upgrade", "slug": "upgrade-" + uuid.NewString()[:8]})
	if org.Status != http.StatusOK {
		t.Fatalf("create organization -> %d: %s", org.Status, org.Body)
	}
	u.project = okJSON[struct {
		ID string `json:"id"`
	}](t, u.call(t, u.current, http.MethodPost, "/api/v1/projects", map[string]string{"name": "agent-traces"})).ID
	environments := okJSON[[]struct {
		ID string `json:"id"`
	}](t, u.call(t, u.current, http.MethodGet, "/api/v1/projects/"+u.project+"/environments", nil))
	// One environment per fixture: the three default environments of a project.
	if len(environments) < len(fixtures) {
		t.Fatalf("%d environments, want at least %d", len(environments), len(fixtures))
	}
	for i, name := range fixtures {
		key := u.call(t, u.current, http.MethodPost,
			fmt.Sprintf("/api/v1/projects/%s/environments/%s/api-keys", u.project, environments[i].ID), map[string]string{"name": "upgrade-" + name})
		u.envs[name] = environment{id: environments[i].ID, key: okJSON[struct {
			Secret string `json:"secret"`
		}](t, key).Secret}
	}
}

func (u *upgrade) ingestsFixtures(t *testing.T) {
	for _, name := range fixtures {
		for _, body := range harness.FixtureRequests(t, name+".otlp.json.gz") {
			if res := harness.PostTraces(t, u.current.server(), u.envs[name].key, body); res.Status != http.StatusOK {
				t.Fatalf("%s: POST /v1/traces -> %d: %s", name, res.Status, res.Body)
			}
		}
	}
}

func (u *upgrade) recordsOldServer(t *testing.T) {
	u.before = snapshot{counts: u.tableCounts(t), heads: map[string]string{}}
	for name, env := range u.envs {
		u.before.heads[name] = u.chainHead(t, env.id)
		if u.before.heads[name] == "" {
			t.Errorf("%s: the ledger chain has no head", name)
		}
	}
	if u.before.counts["project"] <= 0 {
		t.Errorf("project rows: %d, want some", u.before.counts["project"])
	}
	if u.before.counts["api_key"] < len(fixtures) {
		t.Errorf("api_key rows: %d, want at least %d", u.before.counts["api_key"], len(fixtures))
	}
	if u.before.counts["session"] <= 0 {
		t.Errorf("session rows: %d, want some", u.before.counts["session"])
	}
}

// marksChains marks every chain as projected by another version, as an upgrade that changes the projection: the new
// code must project every chain again.
func (u *upgrade) marksChains(t *testing.T) {
	marked := u.stack.psql(t, "with u as (update span_rebuild_cursor set projection_tag = '"+otherTag+"' returning 1) select count(*) from u")
	if atoi(t, marked) <= 0 {
		t.Fatalf("no chain was marked: %q", marked)
	}
}

func (u *upgrade) upgrades(t *testing.T) {
	u.stack.stop(t, u.current.name)
	// The documented upgrade runs `bootstrap-roles` of the new image first.
	if roles := u.stack.bootstrapRoles(t, u.to); roles.status != 0 {
		t.Fatalf("bootstrap-roles -> %d: %s", roles.status, roles.output)
	}
	owner := map[string]string{"CTXFLOW_DATABASE_MIGRATION_URL": u.ownerURL()}
	applied := u.migrationCount(t)
	if applied <= 0 {
		t.Fatalf("migrations applied before the upgrade: %d, want some", applied)
	}
	if up := u.stack.run(t, u.to, []string{"migrate"}, owner, 0); up.status != 0 {
		t.Fatalf("migrate -> %d: %s", up.status, up.output)
	}
	// A release with no new migration applies none; one with new migrations only adds to the table.
	if after := u.migrationCount(t); after < applied {
		t.Errorf("migrations applied: %d after the upgrade, %d before", after, applied)
	}
	next := u.stack.run(t, u.to, []string{"migrate"}, owner, 0)
	if next.status != 0 || !strings.Contains(next.output, "migrate: nothing to apply.") {
		t.Fatalf("second migrate -> %d, want 0 with %q: %s", next.status, "migrate: nothing to apply.", next.output)
	}
	// The app role reads the version table and cannot write it.
	harness.Equal(t, "privileges of ctxflow_app on goose_db_version", u.stack.psql(t,
		"select privilege_type from information_schema.role_table_grants where table_name = 'goose_db_version' and grantee = 'ctxflow_app'"), "SELECT\n")
	u.current = u.stack.serve(t, "new", u.to, u.serverEnv(), 300*time.Second)
	if log := u.stack.logOf(t, u.current.name); strings.Contains(log, "migrate: applied") {
		t.Errorf("the new server applied a migration at start:\n%s", log)
	}
}

func (u *upgrade) keepsRows(t *testing.T) {
	harness.Equal(t, "row counts", u.tableCounts(t), u.before.counts)
	for name, env := range u.envs {
		harness.Equal(t, name+" chain head", u.chainHead(t, env.id), u.before.heads[name])
	}
}

func (u *upgrade) rebuilds(t *testing.T) {
	// The session cookie of the old release is not read by this one: the user signs in again and finds the same data.
	u.cookie = u.signUp(t, u.current, u.email, newLinkPath)
	env := map[string]string{"CTXFLOW_DATABASE_URL": u.stack.url(appRole)}
	// Exit 2: another run (for example the server's own) holds the chains: wait and run again.
	status := 2
	for deadline := time.Now().Add(180 * time.Second); status == 2 && time.Now().Before(deadline); {
		r := u.stack.run(t, u.to, []string{"rebuild"}, env, 0)
		if status = r.status; status == 1 {
			t.Fatalf("rebuild -> 1: %s", r.output)
		}
		if status == 2 {
			time.Sleep(3 * time.Second)
		}
	}
	if status != 0 {
		t.Fatalf("rebuild -> %d, want 0", status)
	}
	dry := u.stack.run(t, u.to, []string{"rebuild", "--dry-run"}, env, 0)
	if dry.status != 0 || !strings.Contains(dry.output, "would rebuild 0 chain(s)") {
		t.Fatalf("rebuild --dry-run -> %d, want 0 with %q: %s", dry.status, "would rebuild 0 chain(s)", dry.output)
	}
	// Every chain was projected again: none keeps the other tag (this run or another one did it).
	harness.Equal(t, "chains with no projection or the other tag", u.stack.psql(t,
		"select count(*) from span_rebuild_cursor where projection_tag is null or projection_tag = '"+otherTag+"'"), "0\n")
}

func (u *upgrade) keepsAPIKey(t *testing.T) {
	srv := u.current.server()
	for name, env := range u.envs {
		if res := harness.PostTraces(t, srv, env.key, map[string]any{"resourceSpans": []any{}}); res.Status != http.StatusOK {
			t.Errorf("%s: POST /v1/traces with the old key -> %d", name, res.Status)
		}
	}
	if bad := harness.PostTraces(t, srv, "ctx_00000000_nope", map[string]any{"resourceSpans": []any{}}); bad.Status != http.StatusUnauthorized {
		t.Errorf("POST /v1/traces with a bad key -> %d, want 401", bad.Status)
	}
	projects := okJSON[[]struct {
		ID string `json:"id"`
	}](t, u.call(t, u.current, http.MethodGet, "/api/v1/projects", nil))
	harness.Find(t, projects, "project "+u.project, func(p struct {
		ID string `json:"id"`
	},
	) bool {
		return p.ID == u.project
	})
}

// verifyChain reads the chain verdict of an environment.
func (u *upgrade) verifyChain(t *testing.T, envID string) harness.VerifyBody {
	t.Helper()
	return harness.OK[harness.VerifyBody](t, u.call(t, u.current, http.MethodGet, envPath(envID)+"/chain/verify", nil))
}

func (u *upgrade) chainsVerify(t *testing.T) {
	for name, env := range u.envs {
		verdict := u.verifyChain(t, env.id)
		if !verdict.OK {
			t.Errorf("%s: the chain does not verify: %+v", name, verdict)
		}
		if want := u.expected.Fixtures[name].Spans; verdict.Checked < want {
			t.Errorf("%s: %d events checked, want at least %d", name, verdict.Checked, want)
		}
	}
}

func (u *upgrade) readsSession(t *testing.T) {
	session := harness.OK[harness.SessionBody](t, u.call(t, u.current, http.MethodGet, "/api/v1/auth/session", nil))
	if !regexp.MustCompile(`^upgrade-.*@example\.test$`).MatchString(session.User.Email) {
		t.Errorf("session email %q, want upgrade-*@example.test", session.User.Email)
	}
}

func (u *upgrade) ingestsAfterUpgrade(t *testing.T) {
	env := u.envs["ctxobs"]
	count := func() int {
		return atoi(t, u.stack.psql(t, fmt.Sprintf("select count(*) from evidence_event where environment_id = '%s'", env.id)))
	}
	spansBefore := count()
	now := time.Now().UnixNano()
	span := harness.OTLPSpan{
		"traceId":           strings.ReplaceAll(uuid.NewString(), "-", ""),
		"spanId":            strings.ReplaceAll(uuid.NewString(), "-", "")[:16],
		"name":              "after-upgrade",
		"kind":              1,
		"startTimeUnixNano": strconv.FormatInt(now, 10),
		"endTimeUnixNano":   strconv.FormatInt(now+1_000_000, 10),
	}
	body := harness.ExportOf(harness.ResourceSpans(map[string]any{"attributes": []any{}},
		harness.ScopeSpans(map[string]any{"name": "upgrade-test"}, []harness.OTLPSpan{span})))
	if res := harness.PostTraces(t, u.current.server(), env.key, body); res.Status != http.StatusOK {
		t.Fatalf("POST /v1/traces -> %d: %s", res.Status, res.Body)
	}
	if after := count(); after <= spansBefore {
		t.Errorf("events of the environment: %d after the span, %d before", after, spansBefore)
	}
	if verdict := u.verifyChain(t, env.id); !verdict.OK {
		t.Errorf("the chain does not verify: %+v", verdict)
	}
}

func (u *upgrade) secondStart(t *testing.T) {
	u.stack.stop(t, u.current.name)
	appliedBefore := u.migrationCount(t)
	u.current = u.stack.serve(t, "again", u.to, u.serverEnv(), 300*time.Second)
	log := u.stack.logOf(t, u.current.name)
	if !strings.Contains(log, "migrate: nothing to apply.") {
		t.Errorf("the log lacks %q:\n%s", "migrate: nothing to apply.", log)
	}
	if strings.Contains(log, "migrate: applied") {
		t.Errorf("the second start applied a migration:\n%s", log)
	}
	harness.Equal(t, "migrations applied", u.migrationCount(t), appliedBefore)
}

// envPath is the API path of an environment of the project created on the old server.
func envPath(id string) string { return "/api/v1/environments/" + id }

// atoi parses the output of a SQL count.
func atoi(t *testing.T, text string) int {
	t.Helper()
	n, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil {
		t.Fatalf("not a number: %q", text)
	}
	return n
}

// readExpected reads tests/fixtures/agent-traces/expected.json.
func readExpected(t *testing.T) expectedFigures {
	t.Helper()
	var e expectedFigures
	if err := json.Unmarshal(harness.ReadRepoFile(t, "tests/fixtures/agent-traces/expected.json"), &e); err != nil {
		t.Fatalf("expected.json: %v", err)
	}
	return e
}
