package semconv

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

// minorOf reads MAJOR.MINOR of a release (0.7.1) or of a pre-release of the conventions (0.7.1a0).
var minorOf = regexp.MustCompile(`^(\d+\.\d+)\.\d+(?:a\d+)?$`)

// TestVersionMatchesPackageMinor fails when the synced semconv is of another minor than the release in package.json.
// Fix it with `make -C go semconv-sync ARGS=vX.Y.0`.
func TestVersionMatchesPackageMinor(t *testing.T) {
	body, err := os.ReadFile("../../../package.json")
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(body, &pkg); err != nil {
		t.Fatal(err)
	}
	semconv, release := minorOf.FindStringSubmatch(Version), minorOf.FindStringSubmatch(pkg.Version)
	if semconv == nil || release == nil {
		t.Fatalf("not a MAJOR.MINOR.PATCH[aN] version: semconv %q, package.json %q", Version, pkg.Version)
	}
	if semconv[1] != release[1] {
		t.Errorf("synced semconv %s is not of the minor of package.json %s: run make -C go semconv-sync", Version, pkg.Version)
	}
}

func TestVersionFileFields(t *testing.T) {
	if Version == "" || len(ContentHash) != 12 {
		t.Errorf("Version %q, ContentHash %q", Version, ContentHash)
	}
}
