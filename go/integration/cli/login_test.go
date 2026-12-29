//go:build integration

package cli

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// person is a user of the binary with a configuration directory of their own and no system keyring.
type person struct {
	home string
	env  map[string]string
	// secrets are the tokens that no output may hold.
	secrets []string
}

func newPerson(t *testing.T, secrets ...string) *person {
	t.Helper()
	home := t.TempDir()
	return &person{home: home, secrets: secrets, env: map[string]string{
		"HOME":            home,
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"),
		// A request to the default server, which these tests never mean to send, stops at a closed port.
		"HTTPS_PROXY": "http://127.0.0.1:1",
	}}
}

// invoke runs a command with stdin as its input and checks that no output holds a secret.
func (p *person) invoke(t *testing.T, stdin string, args ...string) harness.CLIResult {
	t.Helper()
	res := harness.RunClientWithInput(t, p.env, stdin, args...)
	for _, secret := range p.secrets {
		assertNoSecret(t, res.Stdout+res.Stderr, secret)
	}
	return res
}

// run is invoke with the exit status the command must end with.
func (p *person) run(t *testing.T, exit int, stdin string, args ...string) harness.CLIResult {
	t.Helper()
	res := p.invoke(t, stdin, args...)
	command := strings.Join(args, " ")
	for _, secret := range p.secrets {
		command = strings.ReplaceAll(command, secret, "<TOKEN>")
	}
	if res.ExitCode != exit {
		t.Fatalf("ctxflow %s: exit %d, want %d\nstdout: %d bytes, stderr: %d bytes", command, res.ExitCode, exit,
			len(res.Stdout), len(res.Stderr))
	}
	return res
}

func (p *person) storePath() string {
	return filepath.Join(p.home, ".config", "ctxflow", "credentials.json")
}

// stored is the content of the credential file.
func (p *person) stored(t *testing.T) string {
	t.Helper()
	content, err := fs.ReadFile(os.DirFS(p.home), ".config/ctxflow/credentials.json")
	if err != nil {
		t.Fatalf("credential file: %v", err)
	}
	return string(content)
}

// assertNotOnDisk checks that no file of the person holds secret.
func (p *person) assertNotOnDisk(t *testing.T, secret string) {
	t.Helper()
	files := os.DirFS(p.home)
	err := fs.WalkDir(files, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := fs.ReadFile(files, path)
		if strings.Contains(string(content), secret) {
			t.Errorf("a token is stored in %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatalf("read the files of the user: %v", err)
	}
}

// whoamiJSON is the object of `ctxflow whoami --json`, which has the keys server, source and identity.
func (p *person) whoamiJSON(t *testing.T, args ...string) map[string]any {
	t.Helper()
	res := p.run(t, 0, "", append([]string{"whoami", "--json"}, args...)...)
	object, isObject := harness.JSONValue(t, []byte(res.Stdout)).(map[string]any)
	if !isObject {
		t.Fatalf("whoami --json is not an object: %s", res.Stdout)
	}
	for _, key := range []string{"server", "source", "identity"} {
		if _, found := object[key]; !found {
			t.Fatalf("whoami --json without %q: %s", key, res.Stdout)
		}
	}
	return object
}

type loginSuite struct {
	s *harness.Server
	w *harness.World
	p *person
	// older is the URL of a second server, which only takes issuedByOlder.
	older string
}

// issuedByOlder is the only token that olderServer takes.
const issuedByOlder = "ctxs_issued_by_the_older_server"

// TestLogin walks the life of a stored token without a system keyring: refused, stored, used, overridden and removed.
// The steps share the files of one user and run in order.
func TestLogin(t *testing.T) {
	s := harness.StartServer(t)
	w := harness.SeedWorld(t, s)
	// Names that no other output holds by chance.
	harness.Exec(t, `update "user" set name = 'Login Owner' where id = $1`, w.A.UserIDs[harness.RoleOwner])
	harness.Exec(t, `update organization set name = 'Login Organization' where id = $1`, w.A.Tenant.TenantID)
	f := &loginSuite{s: s, w: w, older: startOlder(t).url}
	f.p = newPerson(t, w.A.PersonalToken.Secret, w.B.PersonalToken.Secret, outsider, issuedByOlder)
	for _, step := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"a rejected token is exit 3 and nothing is stored", f.rejectsABadToken},
		{"a good token is stored in a file of mode 600, with a warning", f.storesAGoodToken},
		{"login --json says the server, the source and the identity", f.loginMachine},
		{"a command needs no token and no URL", f.worksWithoutAToken},
		{"a token rejected later does not change the stored credential", f.keepsTheStoredCredential},
		{"whoami says who, where and from where, as text", f.whoamiText},
		{"whoami --json", f.whoamiMachine},
		{"--token wins over the stored credential", f.tokenFlagWins},
		{"CTXFLOW_TOKEN wins over the stored credential and login warns of it", f.variableWins},
		{"a second server has its own credential", f.logsInToASecondServer},
		{"logout removes the credential and says the token is still valid", f.logsOut},
		{"the next command is exit 3 and says how to sign in", f.needsALoginAgain},
		{"logout --json says what was removed and revoked", f.logoutMachine},
	} {
		if !t.Run(step.name, step.run) {
			t.FailNow()
		}
	}
}

func (f *loginSuite) token() string { return f.w.A.PersonalToken.Secret }

func (f *loginSuite) login(t *testing.T, exit int, token string) harness.CLIResult {
	t.Helper()
	return f.p.run(t, exit, token+"\n", "login", "--with-token", "--api-url", f.s.BaseURL)
}

// apiIdentity is what GET /api/v1/whoami answers to token: the identity that the command must report.
func (f *loginSuite) apiIdentity(t *testing.T, token string) map[string]any {
	t.Helper()
	res := harness.API(t, f.s, harness.Bearer(token), http.MethodGet, "/api/v1/whoami", nil)
	return res.RequireStatus(t, http.StatusOK).Map(t)
}

// rejectsABadToken: the token is checked before it is stored. A failure with --json writes nothing to stdout.
func (f *loginSuite) rejectsABadToken(t *testing.T) {
	f.login(t, 3, outsider)
	res := f.p.run(t, 3, outsider+"\n", "login", "--with-token", "--json", "--api-url", f.s.BaseURL)
	harness.Equal(t, "stdout of a refused login --json", res.Stdout, "")
	if _, err := os.Stat(f.p.storePath()); !os.IsNotExist(err) {
		t.Errorf("a credential file exists after a rejected token (stat: %v)", err)
	}
	f.p.assertNotOnDisk(t, outsider)
	f.p.run(t, 3, "", "projects", "list", "--api-url", f.s.BaseURL)
}

// storesAGoodToken: without a keyring the login works, warns that the file is not encrypted, and the file is private.
func (f *loginSuite) storesAGoodToken(t *testing.T) {
	res := f.login(t, 0, f.token())
	harness.Equal(t, "stdout of login without --json", res.Stdout, "")
	assertContains(t, res.Stderr, f.p.storePath())
	assertContains(t, res.Stderr, "unencrypted")
	info, err := os.Stat(f.p.storePath())
	if err != nil {
		t.Fatalf("credential file: %v", err)
	}
	harness.Equal(t, "mode of the credential file", info.Mode().Perm(), os.FileMode(0o600))
}

// loginMachine: stdout is the one object, the notices stay on stderr.
func (f *loginSuite) loginMachine(t *testing.T) {
	res := f.p.run(t, 0, f.token()+"\n", "login", "--with-token", "--json", "--api-url", f.s.BaseURL)
	assertObject(t, "login --json", res.Stdout,
		map[string]any{"server": f.s.BaseURL, "source": "file", "identity": f.apiIdentity(t, f.token())})
	assertContains(t, res.Stderr, "unencrypted")
}

// assertObject checks that stdout is one JSON object with exactly the members of want.
func assertObject(t *testing.T, what, stdout string, want map[string]any) {
	t.Helper()
	var got any
	harness.DecodeJSON(t, stdout, &got)
	harness.AssertJSONEqual(t, what, got, harness.JSON(t, want))
}

// worksWithoutAToken: the URL of the last login and its stored credential are used.
func (f *loginSuite) worksWithoutAToken(t *testing.T) {
	res := f.p.run(t, 0, "", "projects", "list", "--json")
	assertContains(t, res.Stdout, f.w.A.Tenant.ProjectID)
	assertNoSecret(t, res.Stdout, f.w.B.Tenant.ProjectID)
}

func (f *loginSuite) whoamiText(t *testing.T) {
	email, isText := harness.JSONAt(t, f.apiIdentity(t, f.token()), "user", "email").(string)
	if !isText {
		t.Fatal("the API gives no email")
	}
	text := f.p.run(t, 0, "", "whoami").Stdout
	// Where the credential came from is told by the file that holds it.
	for _, fact := range []string{"Login Owner", email, "Login Organization", f.s.BaseURL, f.p.storePath()} {
		assertContains(t, text, fact)
	}
	// The email of the seeded user holds the word too, so the role is read from its own line.
	if !regexp.MustCompile(`(?m)^Role\s+owner$`).MatchString(text) {
		t.Errorf("no role in:\n%s", text)
	}
}

func (f *loginSuite) whoamiMachine(t *testing.T) {
	got := f.p.whoamiJSON(t)
	harness.Equal(t, "server", got["server"], any(f.s.BaseURL))
	harness.Equal(t, "source", got["source"], any("file"))
	harness.Equal(t, "identity", got["identity"], any(f.apiIdentity(t, f.token())))
}

func (f *loginSuite) tokenFlagWins(t *testing.T) {
	other := f.w.B.PersonalToken.Secret
	got := f.p.whoamiJSON(t, "--token", other)
	harness.Equal(t, "source", got["source"], any("flag"))
	harness.Equal(t, "server", got["server"], any(f.s.BaseURL))
	harness.Equal(t, "identity", got["identity"], any(f.apiIdentity(t, other)))
	f.p.run(t, 3, "", "projects", "list", "--token", outsider)
}

// keepsTheStoredCredential: a refused token leaves what was stored as it was.
func (f *loginSuite) keepsTheStoredCredential(t *testing.T) {
	before := f.p.stored(t)
	f.login(t, 3, outsider)
	if f.p.stored(t) != before {
		t.Error("the credential file changed after a rejected token")
	}
	f.p.run(t, 0, "", "projects", "list")
}

// variableWins: CTXFLOW_TOKEN is used over the stored credential, and a login that stores one says so.
func (f *loginSuite) variableWins(t *testing.T) {
	other := f.w.B.PersonalToken.Secret
	f.p.env["CTXFLOW_TOKEN"] = other
	defer delete(f.p.env, "CTXFLOW_TOKEN")

	got := f.p.whoamiJSON(t)
	harness.Equal(t, "source", got["source"], any("environment"))
	harness.Equal(t, "server", got["server"], any(f.s.BaseURL))
	harness.Equal(t, "identity", got["identity"], any(f.apiIdentity(t, other)))

	res := f.login(t, 0, f.token())
	assertContains(t, res.Stdout+res.Stderr, "CTXFLOW_TOKEN")
}

// logsInToASecondServer leaves the first server as the one of the last login.
func (f *loginSuite) logsInToASecondServer(t *testing.T) {
	res := f.p.run(t, 0, issuedByOlder+"\n", "login", "--with-token", "--json", "--api-url", f.older)
	// This server cannot say who the token is.
	assertObject(t, "login --json without whoami", res.Stdout,
		map[string]any{"server": f.older, "source": "file", "identity": nil})
	f.p.run(t, 0, "", "projects", "list")
	f.login(t, 0, f.token())
}

func (f *loginSuite) logsOut(t *testing.T) {
	res := f.p.run(t, 0, "", "logout")
	output := res.Stdout + res.Stderr
	assertContains(t, output, f.s.BaseURL)
	if !regexp.MustCompile(`(?i)still|remains|not revoked`).MatchString(output) {
		t.Errorf("logout does not say that the token is still valid on the server:\n%s", output)
	}
	f.p.assertNotOnDisk(t, f.token())
	// The token was not revoked: the message is true.
	f.apiIdentity(t, f.token())
	// Only the credential of this URL is gone: the other server still gets its own.
	f.p.run(t, 0, "", "projects", "list", "--api-url", f.older)
}

func (f *loginSuite) needsALoginAgain(t *testing.T) {
	res := f.p.run(t, 3, "", "projects", "list")
	harness.Equal(t, "stdout", res.Stdout, "")
	assertContains(t, res.Stderr, "ctxflow login")
	f.p.run(t, 3, "", "projects", "list", "--api-url", f.s.BaseURL)
}

// logoutMachine: a stored token is removed and not revoked; with nothing to remove the exit status is still 0.
func (f *loginSuite) logoutMachine(t *testing.T) {
	f.login(t, 0, f.token())
	for _, removed := range []bool{true, false} {
		res := f.p.run(t, 0, "", "logout", "--json", "--api-url", f.s.BaseURL)
		assertObject(t, "logout --json", res.Stdout,
			map[string]any{"server": f.s.BaseURL, "removed": removed, "revoked": false})
	}
	f.p.assertNotOnDisk(t, f.token())
	// Not revoked: the token still works on the server.
	f.apiIdentity(t, f.token())
}

// movedToDefault begins the line that says where the commands without a URL go after a logout.
const movedToDefault = "Commands without a URL now go to"

// logIn stores the token that olderServer takes for server, which becomes the one of the last login.
func (p *person) logIn(t *testing.T, server string) {
	t.Helper()
	p.run(t, 0, issuedByOlder+"\n", "login", "--with-token", "--api-url", server)
}

// logOut signs out of the current server and returns the notices.
func (p *person) logOut(t *testing.T) string {
	t.Helper()
	res := p.do(t, 0, "logout")
	harness.Equal(t, "stdout of logout without --json", res.Stdout, "")
	return res.Stderr
}

// TestLogoutMessage checks what logout says about where the commands with no URL go.
func TestLogoutMessage(t *testing.T) {
	t.Run("with CTXFLOW_API_URL their server did not change", logoutWithServerVariable)
	t.Run("without it they go to the default server", logoutToDefault)
	t.Run("the servers still signed in to are listed", logoutListsOtherServers)
}

func logoutWithServerVariable(t *testing.T) {
	server := startOlder(t).url
	p := newPerson(t, issuedByOlder)
	p.logIn(t, server)
	p.env["CTXFLOW_API_URL"] = server

	notices := p.logOut(t)

	assertContains(t, notices, server)
	if strings.Contains(notices, movedToDefault) {
		t.Errorf("logout says that the commands moved:\n%s", notices)
	}
}

func logoutToDefault(t *testing.T) {
	server := startOlder(t).url
	p := newPerson(t, issuedByOlder)
	p.logIn(t, server)

	notices := p.logOut(t)

	assertContains(t, notices, movedToDefault+" https://app.ctxflow.sh.")
	if strings.Contains(notices, "Still signed in") {
		t.Errorf("logout lists a server with no other credential:\n%s", notices)
	}
}

// logoutListsOtherServers also holds a browser session that has ended, which has no stored secret and is not listed.
func logoutListsOtherServers(t *testing.T) {
	s := harness.StartServer(t)
	u, p := newBrowserUser(t), newPerson(t, issuedByOlder)
	signIn(t, p, s, u)
	p.endSession(t, s.BaseURL, u)

	var others []string
	for range 3 {
		others = append(others, startOlder(t).url)
	}
	slices.Sort(others)
	// Logged in from the last to the first, so that the order of the logins is not the order of the list.
	for _, server := range slices.Backward(others) {
		p.logIn(t, server)
	}
	last := startOlder(t).url
	p.logIn(t, last)

	notices := p.logOut(t)

	assertContains(t, notices, movedToDefault+" https://app.ctxflow.sh.")
	assertContains(t, notices, "Still signed in to "+strings.Join(others, ", ")+": use --api-url.")
	if strings.Contains(notices, s.BaseURL) {
		t.Errorf("logout lists a session that has ended:\n%s", notices)
	}
}

// endSession revokes the browser session of u on the server and lets a command find it out, which leaves no secret of
// server in the credential file.
func (p *person) endSession(t *testing.T, server string, u browserUser) {
	t.Helper()
	harness.Exec(t, `update oauth_refresh_token set revoked = now() where user_id = $1`, u.member.UserID)
	p.expire(t, server, time.Time{})
	p.do(t, 3, "projects", "list")
	var store struct {
		Servers map[string]struct {
			Secret *grantSecret `json:"secret"`
		} `json:"servers"`
	}
	harness.DecodeJSON(t, p.stored(t), &store)
	if secret := store.Servers[server].Secret; secret != nil && *secret != (grantSecret{}) {
		t.Fatalf("the ended session of %s still has a secret", server)
	}
}

// TestLoginOnAServerWithoutWhoami covers a server of version 0.7 or earlier. It is a stub because the suite only builds
// the current binary, which has the operation: the stub answers the unknown route as such a server does (404 with an
// error that no operation defines) and GET /projects with 200 to the right token.
func TestLoginOnAServerWithoutWhoami(t *testing.T) {
	old := startOlder(t)
	p := newPerson(t, issuedByOlder)

	p.run(t, 0, issuedByOlder+"\n", "login", "--with-token", "--api-url", old.url)

	got := p.whoamiJSON(t)
	harness.Equal(t, "server", got["server"], any(old.url))
	harness.Equal(t, "source", got["source"], any("file"))
	harness.Equal(t, "identity", got["identity"], nil)
	// The stored token is the one that was checked: the stub refuses any other.
	p.run(t, 0, "", "projects", "list")
}

// TestUnusableCredentialFile checks that a file the binary cannot understand is named in the error and left as it is,
// whatever the command would do with it.
func TestUnusableCredentialFile(t *testing.T) {
	old := startOlder(t)
	for _, c := range []struct {
		name, content string
		mode          os.FileMode
	}{
		{"not JSON", "not the store {", 0o600},
		{"of a later version", `{"version":2,"current":"` + old.url + `","servers":{}}`, 0o600},
		{"without read permission", `{"version":1,"current":"` + old.url + `","servers":{}}`, 0o000},
	} {
		t.Run(c.name, func(t *testing.T) { assertFileLeftAlone(t, old.url, c.content, c.mode) })
	}
}

func assertFileLeftAlone(t *testing.T, url, content string, mode os.FileMode) {
	t.Helper()
	p := newPerson(t, issuedByOlder)
	writeStore(t, p, content, mode)
	for _, args := range [][]string{
		{"projects", "list", "--api-url", url},
		{"login", "--with-token", "--api-url", url},
		{"logout", "--api-url", url},
	} {
		res := p.invoke(t, issuedByOlder+"\n", args...)
		if res.ExitCode == 0 {
			t.Errorf("ctxflow %v: exit 0, want an error", args)
		}
		assertContains(t, res.Stderr, p.storePath())
	}

	info, err := os.Stat(p.storePath())
	if err != nil {
		t.Fatalf("credential file: %v", err)
	}
	harness.Equal(t, "mode of the credential file", info.Mode().Perm(), mode)
	if err := os.Chmod(p.storePath(), 0o600); err != nil {
		t.Fatalf("make the credential file readable: %v", err)
	}
	harness.Equal(t, "content of the credential file", p.stored(t), content)
}

// writeStore puts a credential file in the configuration of p.
func writeStore(t *testing.T, p *person, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p.storePath()), 0o700); err != nil {
		t.Fatalf("configuration directory: %v", err)
	}
	if err := os.WriteFile(p.storePath(), []byte(content), 0o600); err != nil {
		t.Fatalf("write the credential file: %v", err)
	}
	if err := os.Chmod(p.storePath(), mode); err != nil {
		t.Fatalf("mode of the credential file: %v", err)
	}
}

// startOlder starts olderServer with the token issuedByOlder.
func startOlder(t *testing.T) *fakeAPI {
	t.Helper()
	return startFake(t, olderServer(issuedByOlder))
}

// olderServer answers as a server that has GET /projects and no whoami.
func olderServer(token string) http.HandlerFunc {
	projects := envelope(http.StatusOK, `[]`)
	refused := envelope(http.StatusUnauthorized,
		`{"defined":true,"code":"UNAUTHORIZED","status":401,"message":"Unauthorized"}`)
	unknown := envelope(http.StatusNotFound, `{"defined":false,"code":"NOT_FOUND","status":404,"message":"Not found"}`)
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method != http.MethodGet || r.URL.Path != "/api/v1/projects":
			unknown(w, r)
		case r.Header.Get("Authorization") != "Bearer "+token:
			refused(w, r)
		default:
			projects(w, r)
		}
	}
}
