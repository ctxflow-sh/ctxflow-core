//go:build integration

package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// outsider is shaped like a key and belongs to nobody.
const outsider = "ctxs_wrong_token_of_the_test"

type tokenSuite struct {
	s *harness.Server
	w *harness.World
}

// TestTokenSafety checks where the token goes and that no output holds it.
func TestTokenSafety(t *testing.T) {
	s := harness.StartServer(t)
	f := &tokenSuite{s: s, w: harness.SeedWorld(t, s)}
	t.Run("plain http outside loopback is refused before any request", f.refusesPlainHTTP)
	t.Run("a redirect is not followed", f.doesNotFollowARedirect)
	t.Run("--token wins over CTXFLOW_TOKEN", f.tokenFlagWins)
	t.Run("--api-url wins over CTXFLOW_API_URL", f.urlFlagWins)
	t.Run("help, wrong use and a network failure do not print it", f.otherOutputs)
	t.Run("an error of the server that repeats it does not print it", f.echoedByTheServer)
}

func (f *tokenSuite) token() string { return f.w.A.PersonalToken.Secret }

// call runs a command and checks that neither stdout nor stderr holds one of the tokens.
func (f *tokenSuite) call(t *testing.T, env map[string]string, args ...string) harness.CLIResult {
	t.Helper()
	res := harness.RunClient(t, env, args...)
	assertNoSecret(t, res.Stdout+res.Stderr, f.token())
	assertNoSecret(t, res.Stdout+res.Stderr, outsider)
	return res
}

func (f *tokenSuite) assertExit(t *testing.T, env map[string]string, exit int, args ...string) {
	t.Helper()
	res := f.call(t, env, args...)
	command := strings.ReplaceAll(strings.Join(args, " "), f.token(), "<TOKEN>")
	harness.Equal(t, "exit status of "+command, res.ExitCode, exit)
}

func (f *tokenSuite) refusesPlainHTTP(t *testing.T) {
	// 192.0.2.1 is reserved for documentation: a request to it would end in a time limit (7), not in wrong use (2).
	const remote = "http://192.0.2.1"
	f.assertExit(t, map[string]string{"CTXFLOW_API_URL": remote, "CTXFLOW_TOKEN": f.token()}, 2,
		"projects", "list", "--timeout", "2s", "--no-retry")
	f.assertExit(t, client(f.s, f.token()), 2, "projects", "list", "--api-url", remote, "--timeout", "2s", "--no-retry", "--json")
}

func (f *tokenSuite) doesNotFollowARedirect(t *testing.T) {
	target := startFake(t, envelope(http.StatusOK, `[]`))
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		source := startFake(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.url+"/api/v1/projects", status)
		})
		env := map[string]string{"CTXFLOW_API_URL": source.url, "CTXFLOW_TOKEN": f.token()}
		f.assertExit(t, env, 1, "projects", "list")
		f.assertExit(t, env, 1, "projects", "create", "--name", "x", "--json")
		harness.Equal(t, "requests to the server that redirects", source.hits.Load(), int64(2))
	}
	harness.Equal(t, "requests to the target of the redirect", target.hits.Load(), int64(0))
}

func (f *tokenSuite) tokenFlagWins(t *testing.T) {
	f.assertExit(t, client(f.s, outsider), 0, "projects", "list", "--token", f.token())
	f.assertExit(t, client(f.s, f.token()), 3, "projects", "list", "--token", outsider)
}

func (f *tokenSuite) urlFlagWins(t *testing.T) {
	other := startFake(t, envelope(http.StatusOK, `[]`))
	env := map[string]string{"CTXFLOW_API_URL": other.url, "CTXFLOW_TOKEN": f.token()}
	f.assertExit(t, env, 0, "projects", "list", "--api-url", f.s.BaseURL)
	harness.Equal(t, "requests to the server of CTXFLOW_API_URL", other.hits.Load(), int64(0))
}

func (f *tokenSuite) otherOutputs(t *testing.T) {
	env := client(f.s, f.token())
	f.assertExit(t, env, 0, "projects", "--help")
	f.assertExit(t, env, 0, "projects", "list", "--help")
	f.assertExit(t, env, 2, "projects", f.token())
	f.assertExit(t, env, 2, f.token(), "list")
	f.assertExit(t, env, 2, "projects", "list", "--token", f.token(), "--no-such-flag")

	// given by mistake as the value of another flag
	f.assertExit(t, env, 2, "projects", "list", "--timeout", f.token())

	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	offline := map[string]string{"CTXFLOW_API_URL": closed.URL, "CTXFLOW_TOKEN": f.token()}
	f.assertExit(t, offline, 7, "projects", "list", "--no-retry")
	f.assertExit(t, offline, 7, "projects", "list", "--no-retry", "--json")
}

// echoedByTheServer covers a server whose error message holds the token it was sent; call checks that it is in no output.
func (f *tokenSuite) echoedByTheServer(t *testing.T) {
	fake := startFake(t, envelope(http.StatusBadRequest,
		`{"defined":true,"code":"BAD_REQUEST","status":400,"message":"rejected credential `+f.token()+`"}`))
	env := map[string]string{"CTXFLOW_API_URL": fake.url, "CTXFLOW_TOKEN": f.token()}

	f.assertExit(t, env, 1, "projects", "list")
	res := f.call(t, env, "projects", "list", "--json")
	harness.Equal(t, "exit status with --json", res.ExitCode, 1)
	harness.Equal(t, "stdout", res.Stdout, "")
	object, isObject := lastLine(t, res.Stderr).(map[string]any)
	if !isObject {
		t.Fatal("the last line of stderr is not a JSON object")
	}
	harness.Equal(t, "code", object["code"], any("BAD_REQUEST"))
	harness.Equal(t, "requests", fake.hits.Load(), int64(2))
}
