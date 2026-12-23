//go:build integration

// Package versioncheck tests the daily version check: the call to the license server (a stand-in), what is stored, and
// GET /api/v1/version-check, the read of the instance admins.
//
// The cases share the single row of version_check, so none of them runs in parallel. A server with a version always
// gets the URL of the stand-in: no test calls a real license server.
package versioncheck

import (
	"net/http"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	// oldVersion is the version of a server a release behind newVersion.
	oldVersion = "0.8.0"
	newVersion = "0.8.1"
	// noBuildVersion is what a build with no version calls itself.
	noBuildVersion = "0.0.0-dev"

	checkPath  = "/v1/version-check"
	statusPath = "/api/v1/version-check"

	upgradeURLOfNew  = "https://github.com/ctxflow-sh/ctxflow-core/blob/v0.8.1/deploy/README.md#upgrade"
	upgradeURLOfMain = "https://github.com/ctxflow-sh/ctxflow-core/blob/main/deploy/README.md#upgrade"

	notesURL    = "https://example.test/releases/0.8.1"
	publishedAt = 1_797_950_000
)

type suite struct {
	stub *harness.LicenseStub
	w    *harness.World
	// adminEmail is the instance admin of every server: the owner of organization A.
	adminEmail string
}

// statusBody is the body of GET /api/v1/version-check.
type statusBody struct {
	Enabled        bool       `json:"enabled"`
	CurrentVersion string     `json:"currentVersion"`
	CheckedAt      *time.Time `json:"checkedAt"`
	Latest         *release   `json:"latest"`
	Outdated       *bool      `json:"outdated"`
	Supported      *bool      `json:"supported"`
	Advisories     []advisory `json:"advisories"`
	UpgradeURL     string     `json:"upgradeUrl"`
}

type release struct {
	Version     string    `json:"version"`
	PublishedAt time.Time `json:"publishedAt"`
	NotesURL    string    `json:"notesUrl"`
}

type advisory struct {
	Severity string `json:"severity"`
	FixedIn  string `json:"fixedIn"`
	URL      string `json:"url"`
}

// checkRow is the row of version_check.
type checkRow struct {
	PingID         string     `db:"ping_id"`
	NextCheckAt    time.Time  `db:"next_check_at"`
	CheckedAt      *time.Time `db:"checked_at"`
	CheckedVersion *string    `db:"checked_version"`
	Answer         *string    `db:"answer"`
}

func TestVersionCheck(t *testing.T) {
	f := &suite{stub: harness.StartLicenseStub(t)}
	// A server with no version never checks, so seeding the world through it starts no check.
	seeding := f.start(t, "")
	f.w = harness.SeedWorld(t, seeding)
	f.adminEmail = harness.One[string](t, `select email from "user" where id = $1`, f.w.A.UserIDs[harness.RoleOwner])

	t.Run("an older version is checked once and reads as outdated (AC-3, AC-4, AC-5)", f.olderVersion)
	t.Run("one request per turn (AC-2)", func(t *testing.T) {
		t.Run("two runs in a row make one request, the next one 24 to 25 h later with the same id (AC-2, AC-3)", f.runsInARow)
		t.Run("two servers at once make one request (AC-2)", f.twoServers)
	})
	t.Run("no check (AC-1, AC-6)", func(t *testing.T) {
		t.Run("control: with the check on, an authenticated request starts it (AC-1)", f.activityStartsCheck)
		t.Run("CTXFLOW_VERSION_CHECK=off: no request, no row, enabled false", f.checkOff)
		t.Run("a build with no version: no request, no row, enabled false", f.noVersion)
	})
	t.Run("a failed check keeps the last valid answer (AC-4)", f.failedChecks)
	t.Run("after an upgrade the answer about the old version is not shown (AC-6)", f.afterUpgrade)
	t.Run("only an instance admin may read the status (AC-5)", f.access)
}

// start runs a server against the stand-in license server with the version ("" for a build with no version) and the
// instance admin; extra are further variables as name, value pairs.
func (f *suite) start(t *testing.T, version string, extra ...string) *harness.Server {
	t.Helper()
	env := map[string]string{"CTXFLOW_LICENSE_SERVER_URL": f.stub.BaseURL, "CTXFLOW_INSTANCE_ADMINS": f.adminEmail}
	if version != "" {
		env["CTXFLOW_TEST_VERSION"] = version
	}
	for i := 0; i+1 < len(extra); i += 2 {
		env[extra[i]] = extra[i+1]
	}
	return harness.StartServer(t, harness.WithEnvMap(env))
}

// reset forgets the check: no row, the default answer, no recorded request, and the job counts as just run, so that
// no authenticated request starts it and a case runs it by hand.
func (f *suite) reset(t *testing.T) {
	t.Helper()
	f.stub.Start(t)
	f.stub.Control(t, "/control/version-check", nil)
	f.stub.Control(t, "/control/clear-requests", nil)
	harness.Exec(t, `delete from version_check`)
	harness.Exec(t, `update job_run set started_at = now() where name = 'version:check'`)
}

// answerWith makes the stand-in answer every later check with a 200 and the body.
func (f *suite) answerWith(t *testing.T, body map[string]any) {
	t.Helper()
	f.stub.Control(t, "/control/version-check", map[string]any{"body": body})
}

// pings are the version checks the stand-in received.
func (f *suite) pings(t *testing.T) []harness.StubRequest {
	t.Helper()
	var out []harness.StubRequest
	for _, r := range f.stub.Requests(t) {
		if r.Path == checkPath {
			out = append(out, r)
		}
	}
	return out
}

// run runs the job now; it must not fail.
func run(t *testing.T, s *harness.Server) {
	t.Helper()
	harness.RunTaskUntil(t, s, harness.TaskVersionCheck, func() bool { return true }, 1)
}

// makeDue makes the next turn due.
func makeDue(t *testing.T) {
	t.Helper()
	harness.Exec(t, `update version_check set next_check_at = 'epoch'`)
}

func rows(t *testing.T) []checkRow {
	t.Helper()
	return harness.Rows[checkRow](t, `select ping_id, next_check_at, checked_at, checked_version, answer::text as answer from version_check`)
}

func row(t *testing.T) checkRow {
	t.Helper()
	return harness.One[checkRow](t, `select ping_id, next_check_at, checked_at, checked_version, answer::text as answer from version_check`)
}

// dbNow is the clock of the database, the one next_check_at is set with.
func dbNow(t *testing.T) time.Time {
	t.Helper()
	// A pointer: the helper reads a struct column by column.
	return *harness.One[*time.Time](t, `select clock_timestamp()`)
}

// assertNextTurn checks that a turn taken between from and now put the next one lo to hi later.
func assertNextTurn(t *testing.T, from time.Time, lo, hi time.Duration) {
	t.Helper()
	next, to := row(t).NextCheckAt, dbNow(t)
	if next.Before(from.Add(lo)) || next.After(to.Add(hi)) {
		t.Errorf("next_check_at is %v after the run, want %v to %v", next.Sub(from), lo, hi)
	}
}

// readStatus reads the status as the instance admin.
func (f *suite) readStatus(t *testing.T, s *harness.Server) statusBody {
	t.Helper()
	r := harness.Get(t, s, f.w.A.As(harness.RoleOwner), statusPath).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	return harness.OKExact[statusBody](t, r)
}

// noAnswer is the status with nothing to say about the running version.
func noAnswer(enabled bool, version string) statusBody {
	return statusBody{Enabled: enabled, CurrentVersion: version, Advisories: []advisory{}, UpgradeURL: upgradeURLOfMain}
}

// outdatedAnswer is the wire answer about oldVersion: newVersion is out and fixes two advisories.
func outdatedAnswer() map[string]any {
	return map[string]any{
		"latest":   map[string]any{"version": newVersion, "published_at": publishedAt, "notes_url": notesURL},
		"outdated": true, "supported": true, "min_supported": "0.7.0",
		"advisories": []any{
			map[string]any{"severity": "critical", "fixed_in": newVersion, "advisory_url": "https://example.test/advisories/first"},
			map[string]any{"severity": "low", "fixed_in": newVersion, "advisory_url": "https://example.test/advisories/second"},
		},
	}
}

// outdatedStatus is what the status says after outdatedAnswer, but checkedAt.
func outdatedStatus() statusBody {
	return statusBody{
		Enabled: true, CurrentVersion: oldVersion,
		Latest:   &release{Version: newVersion, PublishedAt: time.Unix(publishedAt, 0).UTC(), NotesURL: notesURL},
		Outdated: new(true), Supported: new(true),
		Advisories: []advisory{
			{Severity: "critical", FixedIn: newVersion, URL: "https://example.test/advisories/first"},
			{Severity: "low", FixedIn: newVersion, URL: "https://example.test/advisories/second"},
		},
		UpgradeURL: upgradeURLOfNew,
	}
}

// checkOld starts a server of oldVersion and lets it store outdatedAnswer.
func (f *suite) checkOld(t *testing.T) *harness.Server {
	t.Helper()
	f.reset(t)
	s := f.start(t, oldVersion)
	f.answerWith(t, outdatedAnswer())
	run(t, s)
	if row(t).CheckedAt == nil {
		t.Fatalf("the valid answer was not stored; server output:\n%s", s.Output())
	}
	return s
}
