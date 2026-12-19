//go:build integration

package demoagent

import (
	"strconv"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// statusBody is the answer of the status route.
type statusBody struct {
	Enabled bool `json:"enabled"`
	Chat    bool `json:"chat"`
}

// status reads the status of the demo agent of a server, with no credential.
func status(t *testing.T, s *harness.Server) statusBody {
	t.Helper()
	return harness.OKExact[statusBody](t, harness.Get(t, s, harness.Anonymous, statusPath))
}

func (f *suite) status(t *testing.T) {
	t.Run("is off, with no call to a service, when the URL is unset", func(t *testing.T) {
		harness.Equal(t, "status", status(t, f.off), statusBody{})
	})
	for _, c := range []struct{ name, url, key string }{
		{"a secret shorter than 32 characters", "http://127.0.0.1:9", "short"},
		{"a URL that is not a URL", "not a url", sharedKey},
	} {
		t.Run("is off when the configuration is invalid: "+c.name, func(t *testing.T) {
			harness.Equal(t, "status", status(t, serverFor(t, c.url, c.key)), statusBody{})
		})
	}
	t.Run("is enabled and can chat when the service answers its health check with the shared secret, and caches that for a minute", f.cached)
	t.Run("is enabled with chat false when the service has no AI keys or is down", f.noChat)
}

func (f *suite) cached(t *testing.T) {
	stub := startStub(t, true)
	server := serverFor(t, stub.URL, sharedKey)
	harness.Equal(t, "status", status(t, server), statusBody{Enabled: true, Chat: true})
	health := harness.Only(t, stub.healthCalls(), "health checks")
	harness.Equal(t, "authorization", health.Authorization, "Bearer "+sharedKey)

	// The service loses its AI keys: the answer within the minute is the cached one.
	stub.setChat(false)
	harness.Equal(t, "status", status(t, server), statusBody{Enabled: true, Chat: true})
	harness.Equal(t, "health checks", len(stub.healthCalls()), 1)
}

func (f *suite) noChat(t *testing.T) {
	withoutKeys := serverFor(t, startStub(t, false).URL, sharedKey)
	down := serverFor(t, "http://127.0.0.1:"+strconv.Itoa(harness.ClosedPort(t)), sharedKey)
	for _, server := range []*harness.Server{withoutKeys, down} {
		harness.Equal(t, "status", status(t, server), statusBody{Enabled: true})
	}
}
