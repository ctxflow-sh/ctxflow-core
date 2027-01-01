package harness

import (
	"net/http"
	"strings"
	"testing"
)

// keyNotAccepted is the message of an operation that takes only a session to a valid key or access token.
const keyNotAccepted = "This endpoint does not accept API keys or access tokens"

// APIResourceMetadata is the parameter of the challenge of the REST API of s, with OAuth on: where the metadata of the
// resource is (RFC 9728).
func (s *Server) APIResourceMetadata() map[string]string {
	return map[string]string{"resource_metadata": s.BaseURL + "/.well-known/oauth-protected-resource/api/v1"}
}

// bearerChallenge parses a WWW-Authenticate value of the Bearer scheme into its parameters; ok is false for another
// scheme or a value that is not `Bearer` followed by name="value" pairs, each name once.
func bearerChallenge(value string) (params map[string]string, ok bool) {
	params = map[string]string{}
	if value == "Bearer" {
		return params, true
	}
	rest, ok := strings.CutPrefix(value, "Bearer ")
	if !ok {
		return nil, false
	}
	for pair := range strings.SplitSeq(rest, ",") {
		name, quoted, found := strings.Cut(strings.TrimSpace(pair), "=")
		unquoted, opened := strings.CutPrefix(quoted, `"`)
		unquoted, closed := strings.CutSuffix(unquoted, `"`)
		if _, repeated := params[name]; repeated || !found || !opened || !closed {
			return nil, false
		}
		params[name] = unquoted
	}
	return params, true
}

// AssertBearerChallenge requires that r challenges once, with the Bearer scheme and exactly the parameters want.
func AssertBearerChallenge(t testing.TB, r Resp, want map[string]string) {
	t.Helper()
	values := r.Header.Values("WWW-Authenticate")
	if len(values) != 1 {
		t.Errorf("%s %s: %d WWW-Authenticate values %q, want one", r.method, r.target, len(values), values)
		return
	}
	value := values[0]
	params, ok := bearerChallenge(value)
	if !ok {
		t.Errorf("%s %s: WWW-Authenticate %q is not a Bearer challenge", r.method, r.target, value)
		return
	}
	Equal(t, "WWW-Authenticate of "+r.method+" "+r.target, params, want)
}

// AssertKeyNotAccepted requires the answer of an operation that takes only a session to a valid key or access token.
func AssertKeyNotAccepted(t testing.TB, r Resp) {
	t.Helper()
	e := AssertCode(t, r, http.StatusForbidden, "FORBIDDEN")
	Equal(t, "message of "+r.method+" "+r.target, e.Message, keyNotAccepted)
}

// Call is one request of an error table.
type Call struct {
	Name, Method, Path string
	Body               any
}

// AssertRefused sends the calls as cred, one subtest each: each gets the status and the code, and no row of either
// organization of w changes. C is Call or a type of the test package with its fields.
func AssertRefused[C ~struct {
	Name, Method, Path string
	Body               any
}](t *testing.T, s *Server, w *World, cred Credential, status int, code string, calls []C) {
	t.Helper()
	for _, item := range calls {
		c := Call(item)
		t.Run(c.Name, func(t *testing.T) {
			before := SnapshotWorld(t, w)
			AssertCode(t, API(t, s, cred, c.Method, c.Path, c.Body), status, code)
			before.AssertUnchanged(t, w)
		})
	}
}
