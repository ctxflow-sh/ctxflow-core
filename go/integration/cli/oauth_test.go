//go:build integration

package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// commandLimit bounds the wait for a command; it is far above what any of them takes.
const commandLimit = 90 * time.Second

// authorizeLine is the whole line of the address the user is told to visit.
var authorizeLine = regexp.MustCompile(`(?m)^\s*(https?://\S+/api/auth/oauth2/authorize\?\S+)[ \t\r]*\n`)

// browserUser is a user with a session of the web app, in an organization of their own with one project.
type browserUser struct {
	tenant harness.Tenant
	member harness.Member
}

func newBrowserUser(t *testing.T) browserUser {
	t.Helper()
	tenant := harness.SeedTenant(t, "cli-oauth")
	member := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleOwner})
	// Names that no other output holds by chance.
	harness.Exec(t, `update "user" set name = 'Browser Person' where id = $1`, member.UserID)
	harness.Exec(t, `update organization set name = 'Browser Organization' where id = $1`, tenant.TenantID)
	return browserUser{tenant: tenant, member: member}
}

// grant is what the credential file holds for a browser login.
type grant struct {
	Kind          string      `json:"kind"`
	Storage       string      `json:"storage"`
	RenewingSince *time.Time  `json:"renewingSince"`
	Secret        grantSecret `json:"secret"`
}

// grantSecret is the tokens of a browser login.
type grantSecret struct {
	Access  string    `json:"access"`
	Refresh string    `json:"refresh"`
	Expiry  time.Time `json:"expiry"`
}

func (p *person) grant(t *testing.T, server string) grant {
	t.Helper()
	var store struct {
		Servers map[string]grant `json:"servers"`
	}
	if err := json.Unmarshal([]byte(p.stored(t)), &store); err != nil {
		t.Fatalf("credential file: %v", err)
	}
	got, found := store.Servers[server]
	if !found || got.Secret.Access == "" || got.Secret.Refresh == "" {
		t.Fatalf("the credential file has no tokens for %s", server)
	}
	return got
}

// expire makes the stored access token of server expired an hour ago, and notes a renewal in course since renewing
// when it is not the zero time. Every other member of the file is kept.
func (p *person) expire(t *testing.T, server string, renewing time.Time) {
	t.Helper()
	store, isObject := harness.JSONValue(t, []byte(p.stored(t))).(map[string]any)
	if !isObject {
		t.Fatal("the credential file is not an object")
	}
	entry, isEntry := harness.JSONAt(t, store, "servers", server).(map[string]any)
	secret, isSecret := harness.JSONAt(t, store, "servers", server, "secret").(map[string]any)
	if !isEntry || !isSecret {
		t.Fatalf("the credential file has no secret for %s", server)
	}
	secret["expiry"] = time.Now().Add(-time.Hour).Format(time.RFC3339)
	if !renewing.IsZero() {
		entry["renewingSince"] = renewing.Format(time.RFC3339)
	}
	writeStore(t, p, harness.JSON(t, store), 0o600)
}

// hide adds the tokens of the grant to what no later output may hold.
func (p *person) hide(g grant) { p.secrets = append(p.secrets, g.Secret.Access, g.Secret.Refresh) }

// finish waits for a command, checks its exit status and that neither output holds a secret.
func (p *person) finish(t *testing.T, proc *harness.ClientProcess, exit int) harness.CLIResult {
	t.Helper()
	res := proc.Wait(t, commandLimit)
	for _, secret := range p.secrets {
		assertNoSecret(t, res.Stdout+res.Stderr, secret)
	}
	if res.ExitCode != exit {
		t.Fatalf("exit %d, want %d\nstdout: %s\nstderr: %s", res.ExitCode, exit, res.Stdout, res.Stderr)
	}
	return res
}

// do runs a command to its end, within commandLimit.
func (p *person) do(t *testing.T, exit int, args ...string) harness.CLIResult {
	t.Helper()
	return p.finish(t, harness.StartClient(t, p.env, args...), exit)
}

// startLogin starts `ctxflow login` and returns it with the address it asks the user to visit.
func startLogin(t *testing.T, p *person, s *harness.Server) (*harness.ClientProcess, string) {
	t.Helper()
	proc := harness.StartClient(t, p.env, "login", "--api-url", s.BaseURL)
	address := harness.Eventually(t, commandLimit, func() (string, bool) {
		if match := authorizeLine.FindStringSubmatch(proc.Stderr()); match != nil {
			return match[1], true
		}
		if proc.Exited() {
			t.Fatalf("login ended before it gave an address:\n%s", proc.Stderr())
		}
		return "", false
	})
	return proc, address
}

// visit opens the callback of the command line as the browser does, and returns the status and the page.
func visit(t *testing.T, address *url.URL) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), commandLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
	if err != nil {
		t.Fatalf("callback request: %v", err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("callback: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	page, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("callback page: %v", err)
	}
	return res.StatusCode, string(page)
}

// approve consents to the login as the user and checks that the browser would be sent back to this computer.
func approve(t *testing.T, s *harness.Server, u browserUser, address string) *url.URL {
	t.Helper()
	callback := harness.ApproveAuthorization(t, s, u.member.Cookie, address)
	harness.Equal(t, "callback host", callback.Hostname(), "127.0.0.1")
	harness.Equal(t, "callback path", callback.Path, "/callback")
	return callback
}

// signIn is a whole browser login of p as u.
func signIn(t *testing.T, p *person, s *harness.Server, u browserUser) {
	t.Helper()
	proc, address := startLogin(t, p, s)
	status, _ := visit(t, approve(t, s, u, address))
	harness.Equal(t, "status of the callback", status, http.StatusOK)
	p.finish(t, proc, 0)
	p.hide(p.grant(t, s.BaseURL))
}

// tokenRow is a refresh token of the command line in the database.
type tokenRow struct {
	ID      string     `db:"id"`
	Revoked *time.Time `db:"revoked"`
	Rotated *time.Time `db:"rotated_at"`
}

func tokenRows(t *testing.T, u browserUser) []tokenRow {
	t.Helper()
	return harness.Rows[tokenRow](t, `select id, revoked, rotated_at from oauth_refresh_token
		where user_id = $1 and client_id = 'ctxflow-cli' order by created_at, id`, u.member.UserID)
}

// liveTokens is how many refresh tokens of the user can still be used.
func liveTokens(rows []tokenRow) int {
	return len(harness.Select(rows, func(r tokenRow) bool { return r.Revoked == nil }))
}

type browserSuite struct{ s *harness.Server }

// TestOAuth signs in with the browser and follows the session: a refused login, renewal, end, a second login, two
// commands at once, an interrupted renewal and a server without OAuth. The environment has no PATH, so no browser ever opens.
func TestOAuth(t *testing.T) {
	f := &browserSuite{s: harness.StartServer(t)}
	t.Run("login, a command, a renewal and logout", f.lifecycle)
	t.Run("a callback of another issuer ends the login and stores nothing", f.wrongIssuer)
	t.Run("a refused consent is exit 3 and stores nothing", f.deniedConsent)
	t.Run("a new login revokes the earlier session and works", f.secondLogin)
	t.Run("a renewal interrupted a moment ago is repeated and recovers the session", f.recentInterruption)
	t.Run("two commands at once with an expired token rotate once", f.concurrentRenewal)
	t.Run("a renewal interrupted long ago asks for login and leaves the other sessions", f.interruptedRenewal)
	t.Run("a server with OAuth off explains the login with a token", f.oauthOff)
}

func (f *browserSuite) lifecycle(t *testing.T) {
	u, p := newBrowserUser(t), newPerson(t)
	first := f.loginWithForgedState(t, p, u)
	rows := tokenRows(t, u)
	harness.Equal(t, "refresh tokens after the login", [2]int{len(rows), liveTokens(rows)}, [2]int{1, 1})

	assertContains(t, p.do(t, 0, "projects", "list", "--json").Stdout, u.tenant.ProjectID)

	renewed := f.renews(t, p, u, first)
	f.logsOut(t, p, u, renewed)
}

// withQuery is a copy of address with another value of one query parameter.
func withQuery(address *url.URL, name, value string) *url.URL {
	changed := *address
	query := changed.Query()
	query.Set(name, value)
	changed.RawQuery = query.Encode()
	return &changed
}

// loginWithForgedState is the login, with a request of a forged state before the true callback.
func (f *browserSuite) loginWithForgedState(t *testing.T, p *person, u browserUser) grant {
	t.Helper()
	proc, address := startLogin(t, p, f.s)
	callback := approve(t, f.s, u, address)
	code := callback.Query().Get("code")

	status, _ := visit(t, withQuery(callback, "state", "forged-"+callback.Query().Get("state")))
	harness.Equal(t, "status of a forged state", status, http.StatusBadRequest)
	if proc.Exited() {
		t.Fatalf("a forged state ended the login:\n%s", proc.Stderr())
	}
	if _, err := os.Stat(p.storePath()); !os.IsNotExist(err) {
		t.Errorf("a forged state stored a credential (stat: %v)", err)
	}

	status, page := visit(t, callback)
	harness.Equal(t, "status of the callback", status, http.StatusOK)
	res := p.finish(t, proc, 0)
	for _, fact := range []string{"You are signed in", "Browser Person", "Browser Organization"} {
		assertContains(t, page, fact)
	}
	output := res.Stdout + res.Stderr
	for _, fact := range []string{"Browser Person", u.member.Email, "Browser Organization"} {
		assertContains(t, output, fact)
	}

	g := f.assertStored(t, p)
	p.hide(g)
	for _, secret := range []string{code, g.Secret.Access, g.Secret.Refresh} {
		assertNoSecret(t, output, secret)
		assertNoSecret(t, page, secret)
	}
	return g
}

// assertStored checks the credential file of a browser login without a keyring.
func (f *browserSuite) assertStored(t *testing.T, p *person) grant {
	t.Helper()
	info, err := os.Stat(p.storePath())
	if err != nil {
		t.Fatalf("credential file: %v", err)
	}
	harness.Equal(t, "mode of the credential file", info.Mode().Perm(), os.FileMode(0o600))
	g := p.grant(t, f.s.BaseURL)
	harness.Equal(t, "kind and storage", [2]string{g.Kind, g.Storage}, [2]string{"oauth", "file"})
	harness.Equal(t, "renewal in course", g.RenewingSince, (*time.Time)(nil))
	return g
}

// renews forces the expiry of the stored token: the next command renews it, as the database and the file show.
func (f *browserSuite) renews(t *testing.T, p *person, u browserUser, old grant) grant {
	t.Helper()
	before := harness.Only(t, tokenRows(t, u), "refresh token")
	p.expire(t, f.s.BaseURL, time.Time{})
	res := p.do(t, 0, "projects", "list", "--json")
	assertContains(t, res.Stdout, u.tenant.ProjectID)

	g := f.assertStored(t, p)
	for _, secret := range []string{g.Secret.Access, g.Secret.Refresh} {
		assertNoSecret(t, res.Stdout+res.Stderr, secret)
	}
	p.hide(g)
	if g.Secret.Access == old.Secret.Access || g.Secret.Refresh == old.Secret.Refresh {
		t.Error("the renewal left one of the old tokens in the file")
	}
	if !g.Secret.Expiry.After(time.Now()) {
		t.Errorf("the renewed token expires at %s, which is past", g.Secret.Expiry)
	}

	rows := tokenRows(t, u)
	harness.Equal(t, "refresh tokens after the renewal", [2]int{len(rows), liveTokens(rows)}, [2]int{2, 1})
	spent := harness.Find(t, rows, "the old refresh token", func(r tokenRow) bool { return r.ID == before.ID })
	if spent.Rotated == nil {
		t.Error("the old refresh token is not rotated")
	}
	return g
}

func (f *browserSuite) logsOut(t *testing.T, p *person, u browserUser, g grant) {
	t.Helper()
	current := harness.Find(t, tokenRows(t, u), "the current refresh token", func(r tokenRow) bool { return r.Revoked == nil })

	res := p.do(t, 0, "logout", "--json")

	assertContains(t, res.Stderr, f.s.BaseURL)
	assertObject(t, "logout --json", res.Stdout, map[string]any{"server": f.s.BaseURL, "removed": true, "revoked": true})
	rows := tokenRows(t, u)
	harness.Equal(t, "live refresh tokens after logout", liveTokens(rows), 0)
	// Revoked as it is, not spent by one more renewal.
	revoked := harness.Find(t, rows, "the refresh token of the logout", func(r tokenRow) bool { return r.ID == current.ID })
	harness.Equal(t, "rotated_at of the revoked token", revoked.Rotated, (*time.Time)(nil))
	p.assertNotOnDisk(t, g.Secret.Access)
	p.assertNotOnDisk(t, g.Secret.Refresh)
	p.do(t, 3, "projects", "list", "--api-url", f.s.BaseURL)
}

// TestLoginWithoutATerminalInCI checks that the browser login is refused in CI before any request, with the two ways
// that work there. The harness gives the command no terminal. The job of the default server also has no HOME, so no
// place to store, and its suggested command names no server.
func TestLoginWithoutATerminalInCI(t *testing.T) {
	fake := startFake(t, envelope(http.StatusNotFound, `{}`))
	for _, c := range []struct {
		name, suggested string
		args            []string
		defaultServer   bool
	}{
		{"a server of one's own", "login --with-token --api-url " + fake.url, []string{"login", "--api-url", fake.url}, false},
		{"the default server", "login --with-token", []string{"login"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newPerson(t)
			p.env["CI"] = "true"
			if c.defaultServer {
				delete(p.env, "HOME")
				delete(p.env, "XDG_CONFIG_HOME")
			}

			res := p.do(t, 2, c.args...)

			harness.Equal(t, "stdout", res.Stdout, "")
			assertContains(t, res.Stderr, c.suggested)
			assertContains(t, res.Stderr, "CTXFLOW_TOKEN")
			if c.defaultServer && strings.Contains(res.Stderr, "--api-url") {
				t.Errorf("the suggested command names the default server:\n%s", res.Stderr)
			}
			if authorizeLine.MatchString(res.Stderr) {
				t.Errorf("an address to visit is given:\n%s", res.Stderr)
			}
			if _, err := os.Stat(p.storePath()); !os.IsNotExist(err) {
				t.Errorf("a credential file exists (stat: %v)", err)
			}
		})
	}
	harness.Equal(t, "requests to the server", fake.hits.Load(), int64(0))
}

// assertNothingStored checks that a login that did not complete left no credential and no session.
func assertNothingStored(t *testing.T, p *person, u browserUser) {
	t.Helper()
	if _, err := os.Stat(p.storePath()); !os.IsNotExist(err) {
		t.Errorf("a credential file exists (stat: %v)", err)
	}
	harness.Equal(t, "refresh tokens of the user", len(tokenRows(t, u)), 0)
}

// wrongIssuer is a true approval whose callback names another authorization server: the code must not be exchanged.
func (f *browserSuite) wrongIssuer(t *testing.T) {
	u, p := newBrowserUser(t), newPerson(t)
	proc, address := startLogin(t, p, f.s)
	callback := approve(t, f.s, u, address)
	if callback.Query().Get("iss") == "" {
		t.Fatal("the server names no issuer in the callback, so there is none to change")
	}

	_, page := visit(t, withQuery(callback, "iss", "http://127.0.0.1:9/api/auth"))

	assertContains(t, page, "Sign-in was not completed")
	res := proc.Wait(t, commandLimit)
	if res.ExitCode == 0 {
		t.Errorf("exit 0 after a callback of another issuer\nstderr: %s", res.Stderr)
	}
	assertNoSecret(t, res.Stdout+res.Stderr+page, callback.Query().Get("code"))
	assertNothingStored(t, p, u)
}

func (f *browserSuite) deniedConsent(t *testing.T) {
	u, p := newBrowserUser(t), newPerson(t)
	proc, address := startLogin(t, p, f.s)
	callback := harness.DenyAuthorization(t, f.s, u.member.Cookie, address)
	harness.Equal(t, "error of the callback", callback.Query().Get("error"), "access_denied")

	_, page := visit(t, callback)

	assertContains(t, page, "Sign-in was not completed")
	harness.Equal(t, "stdout", p.finish(t, proc, 3).Stdout, "")
	assertNothingStored(t, p, u)
}

func (f *browserSuite) secondLogin(t *testing.T) {
	u, p := newBrowserUser(t), newPerson(t)
	signIn(t, p, f.s, u)
	earlier := harness.Only(t, tokenRows(t, u), "refresh token")

	signIn(t, p, f.s, u)

	rows := tokenRows(t, u)
	harness.Equal(t, "refresh tokens after the second login", [2]int{len(rows), liveTokens(rows)}, [2]int{2, 1})
	replaced := harness.Find(t, rows, "the token of the first login", func(r tokenRow) bool { return r.ID == earlier.ID })
	if replaced.Revoked == nil {
		t.Error("the earlier session is not revoked")
	}
	// The new session works, also after a renewal.
	assertContains(t, p.do(t, 0, "projects", "list", "--json").Stdout, u.tenant.ProjectID)
	p.expire(t, f.s.BaseURL, time.Time{})
	assertContains(t, p.do(t, 0, "projects", "list", "--json").Stdout, u.tenant.ProjectID)
}

// recentInterruption is a command that died in a renewal and another one right after it, inside the 25 s in which the
// renewal may be sent again.
func (f *browserSuite) recentInterruption(t *testing.T) {
	u, p := newBrowserUser(t), newPerson(t)
	signIn(t, p, f.s, u)
	spent := harness.Only(t, tokenRows(t, u), "refresh token")
	f.dieInRenewal(t, p, u, spent.ID)
	cut := p.grant(t, f.s.BaseURL)

	res := p.do(t, 0, "projects", "list", "--json")

	if since := time.Since(*cut.RenewingSince); since >= 25*time.Second {
		t.Fatalf("the second command ended %s after the renewal: too slow to tell anything", since)
	}
	assertContains(t, res.Stdout, u.tenant.ProjectID)
	recovered := f.assertStored(t, p)
	p.hide(recovered)
	assertNoSecret(t, res.Stdout+res.Stderr, recovered.Secret.Access)
	assertNoSecret(t, res.Stdout+res.Stderr, recovered.Secret.Refresh)
	harness.Equal(t, "the spent token is replaced", recovered.Secret.Refresh == cut.Secret.Refresh, false)
	rows := tokenRows(t, u)
	harness.Equal(t, "refresh tokens: one rotation", [2]int{len(rows), liveTokens(rows)}, [2]int{2, 1})
	// The recovered session renews again.
	p.expire(t, f.s.BaseURL, time.Time{})
	p.do(t, 0, "projects", "list")
}

// lockWaiters is how many connections to the database wait for a lock: the requests that HoldLock keeps in the server.
func lockWaiters(t *testing.T) int {
	t.Helper()
	return harness.One[int](t, `select count(*)::int from pg_stat_activity
		where wait_event_type = 'Lock' and datname = current_database()`)
}

// concurrentRenewal holds the row of the refresh token, so that the first renewal stays in the server until the second
// command has reached the credentials too: the two commands surely overlap.
func (f *browserSuite) concurrentRenewal(t *testing.T) {
	u, p := newBrowserUser(t), newPerson(t)
	signIn(t, p, f.s, u)
	p.expire(t, f.s.BaseURL, time.Time{})
	release := harness.HoldLock(t, `select 1 from oauth_refresh_token where user_id = $1 for update`, u.member.UserID)
	first := harness.StartClient(t, p.env, "projects", "list", "--json")
	harness.Eventually(t, commandLimit, func() (bool, bool) { return true, lockWaiters(t) == 1 })
	// The first command is held in the server, so the next one to open the lock of the credentials is the second.
	opened := harness.WatchOpens(t, filepath.Join(filepath.Dir(p.storePath()), "credentials.lock"))
	second := harness.StartClient(t, p.env, "projects", "list", "--json")
	// Without that lock the second command would wait in the server as the first does.
	harness.Eventually(t, commandLimit, func() (bool, bool) { return true, opened() || lockWaiters(t) == 2 })
	release()

	results := []harness.CLIResult{p.finish(t, first, 0), p.finish(t, second, 0)}
	g := p.grant(t, f.s.BaseURL)
	for _, res := range results {
		assertContains(t, res.Stdout, u.tenant.ProjectID)
		assertNoSecret(t, res.Stdout+res.Stderr, g.Secret.Access)
		assertNoSecret(t, res.Stdout+res.Stderr, g.Secret.Refresh)
	}
	p.hide(g)
	rows := tokenRows(t, u)
	harness.Equal(t, "refresh tokens after both commands", [2]int{len(rows), liveTokens(rows)}, [2]int{2, 1})
	// The session is not lost: the next renewal works.
	p.expire(t, f.s.BaseURL, time.Time{})
	p.do(t, 0, "projects", "list")
}

// interruptedRenewal is a computer whose renewal reached the server and whose command died before the answer, long ago:
// its stored token is spent. Sending it again would end every session of the user.
func (f *browserSuite) interruptedRenewal(t *testing.T) {
	u, cut, other := newBrowserUser(t), newPerson(t), newPerson(t)
	signIn(t, cut, f.s, u)
	spent := harness.Only(t, tokenRows(t, u), "refresh token")
	signIn(t, other, f.s, u)
	f.dieInRenewal(t, cut, u, spent.ID)
	// The 30 s in which the server answers the spent token again are over, and so are the 25 s of the client: states
	// reached otherwise only by waiting.
	harness.Exec(t, `update oauth_refresh_token set rotation_replay_expires_at = now() - interval '1 second'
		where user_id = $1 and rotation_replay_expires_at is not null`, u.member.UserID)
	cut.expire(t, f.s.BaseURL, time.Now().Add(-time.Minute))
	before := tokenRows(t, u)

	res := cut.do(t, 3, "projects", "list")

	harness.Equal(t, "stdout", res.Stdout, "")
	assertContains(t, res.Stderr, "ctxflow login")
	harness.Equal(t, "refresh tokens of the user", harness.JSON(t, tokenRows(t, u)), harness.JSON(t, before))

	other.expire(t, f.s.BaseURL, time.Time{})
	assertContains(t, other.do(t, 0, "projects", "list", "--json").Stdout, u.tenant.ProjectID)
	harness.Equal(t, "refresh tokens after the other computer renews", len(tokenRows(t, u)), len(before)+1)
}

// dieInRenewal runs a command that renews the token of the row id, and kills it after it sent the renewal and before it
// could read the answer. The command itself must have recorded that the renewal was in course.
func (f *browserSuite) dieInRenewal(t *testing.T, p *person, u browserUser, id string) {
	t.Helper()
	p.expire(t, f.s.BaseURL, time.Time{})
	held := p.grant(t, f.s.BaseURL)
	release := harness.HoldLock(t, `select 1 from oauth_refresh_token where id = $1 for update`, id)
	// The time in the file may have no fraction of a second.
	started := time.Now().Truncate(time.Second)
	command := harness.StartClient(t, p.env, "projects", "list")
	harness.Eventually(t, commandLimit, func() (bool, bool) { return true, lockWaiters(t) == 1 })
	// Suspended, not killed: the connection stays open, so the server goes on with the renewal.
	command.Suspend(t)

	noted := p.grant(t, f.s.BaseURL)
	if noted.RenewingSince == nil {
		t.Fatal("the renewal is sent and the file does not record it")
	}
	if noted.RenewingSince.Before(started) || noted.RenewingSince.After(time.Now()) {
		t.Errorf("renewal recorded at %s, sent after %s", noted.RenewingSince, started)
	}
	harness.Equal(t, "stored refresh token while the renewal is in course", noted.Secret.Refresh == held.Secret.Refresh, true)

	release()
	harness.Eventually(t, commandLimit, func() (bool, bool) {
		row := harness.Find(t, tokenRows(t, u), "the token in renewal", func(r tokenRow) bool { return r.ID == id })
		return true, row.Rotated != nil
	})
	command.Kill(t)
}

func (f *browserSuite) oauthOff(t *testing.T) {
	off := harness.StartServer(t, harness.WithEnv("CTXFLOW_OAUTH", "off"))
	p := newPerson(t)

	res := p.do(t, 1, "login", "--api-url", off.BaseURL)

	harness.Equal(t, "stdout", res.Stdout, "")
	assertContains(t, res.Stderr, "--with-token")
	// Without the address, the suggested command would send the token to the default server.
	assertContains(t, res.Stderr, "--api-url "+off.BaseURL)
	if authorizeLine.MatchString(res.Stderr) {
		t.Errorf("an address to visit is given:\n%s", res.Stderr)
	}
	if _, err := os.Stat(p.storePath()); !os.IsNotExist(err) {
		t.Errorf("a credential file exists (stat: %v)", err)
	}
}
