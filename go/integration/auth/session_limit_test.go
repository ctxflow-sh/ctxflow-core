//go:build integration

package auth

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// TestAuthRateLimit checks the rate limit of /api/auth.
func TestAuthRateLimit(t *testing.T) {
	s := harness.StartServer(t)
	t.Run("never throttles the read of one's own session, while sign-in stays limited and every 429 says when to retry", func(t *testing.T) {
		member := harness.SeedMember(t, harness.SeedTenant(t, "session-limit"), harness.MemberOpts{})
		// Past the 100 requests per 10 seconds of the default rule.
		for i := 1; i <= 130; i++ {
			if res := harness.Get(t, s, harness.Credential{Cookie: member.Cookie}, "/api/v1/auth/session"); res.Status != http.StatusOK {
				t.Fatalf("get-session #%d -> %d", i, res.Status)
			}
		}
		limited := signInUntilLimited(t, s)
		if retry, err := strconv.Atoi(limited.Header.Get("Retry-After")); err != nil || retry <= 0 {
			t.Errorf("Retry-After %q, want a positive number", limited.Header.Get("Retry-After"))
		}
	})
}

// signInUntilLimited asks for magic links until the server answers 429 (at most 8 times) and returns that answer.
func signInUntilLimited(t *testing.T, s *harness.Server) harness.Resp {
	t.Helper()
	var statuses []string
	for range 8 {
		res := harness.API(t, s, harness.Anonymous, http.MethodPost, "/api/v1/auth/sign-in/magic-link", map[string]any{"email": "nobody@example.test"})
		if res.Status == http.StatusTooManyRequests {
			return res
		}
		statuses = append(statuses, strconv.Itoa(res.Status))
	}
	t.Fatalf("sign-in was never limited: %s", strings.Join(statuses, ","))
	return harness.Resp{}
}
