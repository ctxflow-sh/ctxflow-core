//go:build integration

package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// TestVersion checks `ctxflow --version` and `ctxflow version`: both say the version that the server of the same binary
// serves in info.version, as text or with --json, and need no variable at all.
func TestVersion(t *testing.T) {
	version := servedVersion(t, harness.StartServer(t))
	for _, args := range [][]string{{"--version"}, {"version"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			res := harness.RunClient(t, map[string]string{}, args...)
			harness.Equal(t, "outcome", res, harness.CLIResult{Stdout: "ctxflow " + version + "\n"})
		})
	}
	// --json is taken before and after.
	for _, args := range [][]string{
		{"--version", "--json"}, {"--json", "--version"}, {"version", "--json"}, {"--json", "version"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) { assertVersionObject(t, version, args) })
	}
}

// assertVersionObject checks that the command writes one JSON object with the single member version.
func assertVersionObject(t *testing.T, version string, args []string) {
	t.Helper()
	var got any
	harness.DecodeJSON(t, run(t, map[string]string{}, args...), &got)
	want := harness.JSON(t, map[string]string{"version": version})
	harness.AssertJSONEqual(t, "standard output", got, want)
}

// servedVersion is info.version of GET /api/v1/openapi.json.
func servedVersion(t *testing.T, s *harness.Server) string {
	t.Helper()
	res := harness.Raw(t, s, http.MethodGet, "/api/v1/openapi.json", nil, nil).RequireStatus(t, http.StatusOK)
	var doc struct {
		Info struct {
			Version string `json:"version"`
		} `json:"info"`
	}
	if err := json.Unmarshal(res.Body, &doc); err != nil || doc.Info.Version == "" {
		t.Fatalf("served document without info.version: %v", err)
	}
	return doc.Info.Version
}
