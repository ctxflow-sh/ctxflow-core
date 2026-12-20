//go:build integration

package analyticsaccess

import (
	"net/http"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// awaitWindowRoom waits for the next database minute when less than 2 s of this one remain (the rate window is a minute).
func awaitWindowRoom(t *testing.T) {
	t.Helper()
	left := harness.One[float64](t, `select (60 - extract(epoch from now())::numeric % 60)::float8`)
	if left < 2 {
		time.Sleep(time.Duration((left + 0.2) * float64(time.Second)))
	}
}

func (a *accessSuite) rateLimit(t *testing.T) {
	rateKey := harness.OK[harness.MintedSecret](t, harness.API(t, a.s, a.owner, http.MethodPost, "/api/v1/organization/service-keys",
		map[string]any{"name": "rate", "role": "admin"}))
	t.Run("answers 429 RATE_LIMITED with Retry-After and leaves every row as it was", func(t *testing.T) {
		eachOperation(t, operations(allOperations), func(t *testing.T, op string) {
			c := caseOf(t, op, a.ids)
			awaitWindowRoom(t)
			// the limit is fixed: put the counter of the key at it, in the current window
			harness.Exec(t, `update apikey set request_count = 600, rate_prev_count = 0,
				rate_window_start = to_timestamp(floor(extract(epoch from now()) / 60) * 60) where id = $1`, rateKey.ID)
			before := harness.SnapshotTenant(t, a.w.A.Tenant.TenantID)
			r := a.call(t, harness.Bearer(rateKey.Secret), c)
			harness.AssertCode(t, r, http.StatusTooManyRequests, "RATE_LIMITED")
			harness.AssertRetryAfter(t, r, 1, 60)
			harness.AssertUnchanged(t, a.w.A.Tenant.TenantID, before)
		})
	})
	t.Run("does not limit a session", func(t *testing.T) {
		harness.Exec(t, `update apikey set request_count = 600 where id = $1`, rateKey.ID)
		a.call(t, a.owner, caseOf(t, "listProjects", a.ids)).RequireStatus(t, http.StatusOK)
	})
}
