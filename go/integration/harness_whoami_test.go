//go:build integration

package integration

import (
	"slices"
	"testing"
)

// Whoami is the shape of GET /v1/whoami: what an integrator can learn with only an API key. The Python SDK
// (`ctxflow-otel check`) validates the same shape by hand.
type Whoami struct {
	Project struct {
		Name string `json:"name"`
	} `json:"project"`
	Environment struct {
		Name string `json:"name"`
		// Kind is one of EnvironmentKinds (from the environment slug). A client treats a missing or unknown kind as
		// "unknown", not as an error.
		Kind string `json:"kind"`
	} `json:"environment"`
	// LastEventAt is the ISO 8601 time of the newest event ingested for the environment; nil before the first.
	LastEventAt *string `json:"lastEventAt"`
}

// EnvironmentKinds are the values of Whoami.Environment.Kind.
var EnvironmentKinds = []string{"development", "staging", "production", "other"}

// ParseWhoami decodes the body of GET /v1/whoami and checks its shape: project and environment names, a known kind.
func ParseWhoami(t testing.TB, r Resp) Whoami {
	t.Helper()
	var w map[string]any
	r.Decode(t, &w)
	for _, key := range []string{"project", "environment", "lastEventAt"} {
		if _, ok := w[key]; !ok {
			t.Fatalf("whoami without %q: %s", key, r.Body)
		}
	}
	got := Decode[Whoami](t, r)
	if got.Project.Name == "" || got.Environment.Name == "" || !slices.Contains(EnvironmentKinds, got.Environment.Kind) {
		t.Fatalf("whoami with a bad shape: %s", r.Body)
	}
	return got
}
