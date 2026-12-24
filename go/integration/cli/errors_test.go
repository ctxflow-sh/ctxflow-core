//go:build integration

package cli

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const unknownProject = "00000000-0000-0000-0000-000000000000"

type errorsSuite struct {
	s *harness.Server
	w *harness.World
}

// TestErrors checks what a script and a person get when a command fails: the exit status, an empty stdout, the message
// on stderr and, with --json, the error object of the server on the last line of stderr.
func TestErrors(t *testing.T) {
	s := harness.StartServer(t)
	f := &errorsSuite{s: s, w: harness.SeedWorld(t, s)}
	t.Run("a validation error names the flag of the field, exit 1", f.validationNamesTheFlag)
	t.Run("a validation error of a nested field keeps the rest of the path", f.validationNamesANestedField)
	t.Run("a validation error of a field that is no flag keeps its name", f.validationKeepsOtherNames)
	t.Run("401, exit 3", f.unauthorized)
	t.Run("404 of a thing that does not exist, exit 5", f.notFound)
	t.Run("429 with a long wait fails at once, exit 6", f.rateLimitedForLong)
	t.Run("429 that keeps coming is retried 3 times, then exit 6", f.rateLimitedAfterRetries)
}

func (f *errorsSuite) token() string { return f.w.A.PersonalToken.Secret }

func (f *errorsSuite) validationNamesTheFlag(t *testing.T) {
	want := harness.API(t, f.s, harness.Bearer(f.token()), http.MethodPost, harness.ProjectsPath, map[string]any{"name": ""})
	harness.AssertEnvelope(t, want, http.StatusBadRequest)

	stderr := assertFails(t, client(f.s, f.token()), 1, "projects", "create", "--name", "")
	assertContains(t, stderr, "--name: "+issueMessage(t, want, "name"))

	assertServerError(t, client(f.s, f.token()), 1, want, "projects", "create", "--name", "", "--json")
}

func (f *errorsSuite) validationNamesANestedField(t *testing.T) {
	tenant := f.w.A.Tenant
	path := harness.ProjectsPath + "/" + tenant.ProjectID + "/environments/" + tenant.EnvironmentID + "/scores"
	body := map[string]any{"scores": []any{map[string]any{"number": "x"}}, "traceId": "short"}
	want := harness.API(t, f.s, harness.Bearer(f.token()), http.MethodPost, path, body)
	harness.AssertEnvelope(t, want, http.StatusBadRequest)
	args := []string{
		"scores", "create", "--project-id", tenant.ProjectID, "--environment-id", tenant.EnvironmentID,
		"--scores", `[{"number":"x"}]`, "--trace-id", "short",
	}

	stderr := assertFails(t, client(f.s, f.token()), 1, args...)
	assertContains(t, stderr, "--scores[0].number: "+issueMessage(t, want, "number"))
	assertContains(t, stderr, "--trace-id: "+issueMessage(t, want, "traceId"))

	assertServerError(t, client(f.s, f.token()), 1, want, append(args, "--json")...)
}

func (f *errorsSuite) validationKeepsOtherNames(t *testing.T) {
	fake := startFake(t, envelope(http.StatusBadRequest, `{"defined":true,"code":"VALIDATION","status":400,`+
		`"message":"Input validation failed","data":{"issues":[{"path":["elsewhere"],"message":"is wrong"}]}}`))
	env := map[string]string{"CTXFLOW_API_URL": fake.url, "CTXFLOW_TOKEN": f.token()}

	stderr := assertFails(t, env, 1, "projects", "create", "--name", "x")
	assertContains(t, stderr, "elsewhere: is wrong")
	if strings.Contains(stderr, "--elsewhere") {
		t.Errorf("a field that is no flag is named as one:\n%s", stderr)
	}
}

func (f *errorsSuite) unauthorized(t *testing.T) {
	const bad = "ctxs_not_a_key_of_anybody"
	want := harness.API(t, f.s, harness.Bearer(bad), http.MethodGet, harness.ProjectsPath, nil)
	envelope := harness.AssertEnvelope(t, want, http.StatusUnauthorized)

	stderr := assertFails(t, client(f.s, bad), 3, "projects", "list")
	assertContains(t, stderr, envelope.Message)
	jsonStderr := assertServerError(t, client(f.s, bad), 3, want, "projects", "list", "--json")
	assertNoSecret(t, stderr+jsonStderr, bad)
}

func (f *errorsSuite) notFound(t *testing.T) {
	want := harness.API(t, f.s, harness.Bearer(f.token()), http.MethodGet, harness.ProjectsPath+"/"+unknownProject, nil)
	envelope := harness.AssertEnvelope(t, want, http.StatusNotFound)
	args := []string{"projects", "get", "--project-id", unknownProject}

	stderr := assertFails(t, client(f.s, f.token()), 5, args...)
	assertContains(t, stderr, envelope.Message)
	assertServerError(t, client(f.s, f.token()), 5, want, append(args, "--json")...)
}

const rateLimited = `{"defined":true,"code":"RATE_LIMITED","status":429,"message":"Too many requests"}`

func (f *errorsSuite) rateLimitedForLong(t *testing.T) {
	fake := startFake(t, envelope(http.StatusTooManyRequests, rateLimited, "Retry-After", "120"))
	env := map[string]string{"CTXFLOW_API_URL": fake.url, "CTXFLOW_TOKEN": f.token()}
	howLong := regexp.MustCompile(`\b(120 ?s\b|120 seconds|2m0s|2 minutes)`)

	for _, args := range [][]string{{"projects", "list"}, {"projects", "list", "--json"}} {
		before := fake.hits.Load()
		stderr := assertFails(t, env, 6, args...)
		harness.Equal(t, "requests", fake.hits.Load()-before, int64(1))
		assertContains(t, stderr, "Too many requests")
		if !howLong.MatchString(stderr) {
			t.Errorf("%v: stderr does not say how long to wait:\n%s", args, stderr)
		}
	}
	harness.AssertJSONEqual(t, "error object", lastLine(t, assertFails(t, env, 6, "projects", "list", "--json")), rateLimited)
}

func (f *errorsSuite) rateLimitedAfterRetries(t *testing.T) {
	fake := startFake(t, envelope(http.StatusTooManyRequests, rateLimited, "Retry-After", "1"))
	env := map[string]string{"CTXFLOW_API_URL": fake.url, "CTXFLOW_TOKEN": f.token()}
	start := time.Now()

	stderr := assertFails(t, env, 6, "projects", "create", "--name", "x", "--json")

	harness.Equal(t, "requests", fake.hits.Load(), int64(4))
	if elapsed := time.Since(start); elapsed < 3*time.Second {
		t.Errorf("3 waits of 1 second took %s", elapsed)
	}
	harness.AssertJSONEqual(t, "error object", lastLine(t, stderr), rateLimited)
	// A line for each of the three waits and the message of the failure come before the object.
	lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
	if waits := regexp.MustCompile(`\b1 ?(s\b|second)`).FindAllString(strings.Join(lines[:len(lines)-1], "\n"), -1); len(waits) < 4 {
		t.Errorf("stderr names the wait %d times, want 3 retries and the final failure:\n%s", len(waits), stderr)
	}
}

// assertFails runs a command that must end with the exit status and no standard output, and returns its standard error.
func assertFails(t *testing.T, env map[string]string, exit int, args ...string) string {
	t.Helper()
	res := harness.RunClient(t, env, args...)
	if res.ExitCode != exit || res.Stdout != "" {
		t.Errorf("ctxflow %v: exit %d, want %d, and empty stdout\nstdout: %s\nstderr: %s",
			args, res.ExitCode, exit, res.Stdout, res.Stderr)
	}
	return res.Stderr
}

// assertServerError is assertFails for a --json command: the last line of stderr is the error object of the server, the
// same as the answer want of the API to the same request.
func assertServerError(t *testing.T, env map[string]string, exit int, want harness.Resp, args ...string) string {
	t.Helper()
	stderr := assertFails(t, env, exit, args...)
	harness.AssertJSONEqual(t, "error object on stderr", lastLine(t, stderr), string(want.Body))
	return stderr
}

// lastLine is the last line of stderr as JSON.
func lastLine(t *testing.T, stderr string) any {
	t.Helper()
	text, ended := strings.CutSuffix(stderr, "\n")
	if !ended {
		t.Fatalf("stderr does not end in a newline: %q", stderr)
	}
	return harness.JSONValue(t, []byte(text[strings.LastIndex(text, "\n")+1:]))
}

// issueMessage is the message of the issue of a VALIDATION answer whose path ends in field.
func issueMessage(t *testing.T, r harness.Resp, field string) string {
	t.Helper()
	body := harness.Decode[struct {
		Data struct {
			Issues []struct {
				Path    []any  `json:"path"`
				Message string `json:"message"`
			} `json:"issues"`
		} `json:"data"`
	}](t, r)
	for _, issue := range body.Data.Issues {
		if len(issue.Path) > 0 && issue.Path[len(issue.Path)-1] == field {
			return issue.Message
		}
	}
	t.Fatalf("no issue for %s in %s", field, r.Body)
	return ""
}

func assertContains(t *testing.T, text, part string) {
	t.Helper()
	if !strings.Contains(text, part) {
		t.Errorf("no %q in:\n%s", part, text)
	}
}

// assertNoSecret checks that no output holds the secret. The failure does not print it.
func assertNoSecret(t *testing.T, output, secret string) {
	t.Helper()
	if strings.Contains(output, secret) {
		t.Errorf("a token is in the output:\n%s", strings.ReplaceAll(output, secret, "<TOKEN>"))
	}
}
