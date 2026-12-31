//go:build integration

// Package versioncheck tests the daily version check: the call to the ctxflow hub (a stand-in), what is stored, and
// the notification the instance admins read about it in the notification centre.
//
// The cases share the single row of version_check, so none of them runs in parallel. A server with a version always
// gets the URL of the stand-in: no test calls the real hub.
package versioncheck

import (
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	// oldVersion is the version of a server a release behind newVersion.
	oldVersion = "0.8.0"
	newVersion = "0.8.1"

	checkPath   = "/v1/version-check"
	noticesPath = "/api/v1/notifications"

	notesURL = "https://example.test/releases/0.8.1"
)

// publishedAt is when the release of the stub was published, nine days ago, in seconds since the epoch.
var publishedAt = harness.DateAgo(9).Unix()

type suite struct {
	stub *harness.LicenseStub
	w    *harness.World
	// adminEmail is the instance admin of every server: the owner of organization A.
	adminEmail string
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

	t.Run("an older version is checked once and raises its notification (AC-3, AC-4, AC-5)", f.olderVersion)
	t.Run("one request per turn (AC-2)", func(t *testing.T) {
		t.Run("two runs in a row make one request, the next one 24 to 25 h later with the same id (AC-2, AC-3)", f.runsInARow)
		t.Run("two servers at once make one request (AC-2)", f.twoServers)
	})
	t.Run("no check (AC-1, AC-6)", func(t *testing.T) {
		t.Run("control: with the check on, an authenticated request starts it (AC-1)", f.activityStartsCheck)
		t.Run("CTXFLOW_VERSION_CHECK=off: no request, no row, no notification", f.checkOff)
		t.Run("a build with no version: no request, no row, no notification", f.noVersion)
	})
	t.Run("a failed check keeps the last valid answer (AC-4)", f.failedChecks)
	t.Run("after an upgrade the answer about the old version raises nothing (AC-6)", f.afterUpgrade)
	t.Run("only an instance admin sees what the check found (AC-5)", f.access)
}

// start runs a server against the stand-in hub with the version ("" for a build with no version) and the
// instance admin; extra are further variables as name, value pairs.
func (f *suite) start(t *testing.T, version string, extra ...string) *harness.Server {
	t.Helper()
	env := map[string]string{"CTXFLOW_HUB_URL": f.stub.BaseURL, "CTXFLOW_INSTANCE_ADMINS": f.adminEmail}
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

// notices is the inbox of the instance admin.
func (f *suite) notices(t *testing.T, s *harness.Server) []harness.Notice {
	t.Helper()
	return inboxOf(t, s, f.w.A.As(harness.RoleOwner))
}

// inboxOf is the inbox of cred.
func inboxOf(t *testing.T, s *harness.Server, cred harness.Credential) []harness.Notice {
	t.Helper()
	return harness.OK[harness.Page[harness.Notice]](t, harness.Get(t, s, cred, noticesPath)).Items
}

// assertNoNotice checks that cred has nothing in the inbox, in the archived box nor in the summary.
func assertNoNotice(t *testing.T, s *harness.Server, cred harness.Credential) {
	t.Helper()
	harness.Equal(t, "inbox", len(inboxOf(t, s, cred)), 0)
	archived := harness.OK[harness.Page[harness.Notice]](t, harness.Get(t, s, cred, noticesPath+"?box=archived"))
	harness.Equal(t, "archived box", len(archived.Items), 0)
	summary := harness.OK[struct {
		Unread int             `json:"unread"`
		Banner *harness.Notice `json:"banner"`
	}](t, harness.Get(t, s, cred, noticesPath+"/summary"))
	harness.Equal(t, "unread", summary.Unread, 0)
	harness.Equal(t, "banner", summary.Banner, nil)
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

// checkOld starts a server of oldVersion and lets it store outdatedAnswer.
func (f *suite) checkOld(t *testing.T) *harness.Server {
	t.Helper()
	f.reset(t)
	s := f.start(t, oldVersion)
	harness.CheckVersion(t, s, f.stub, outdatedAnswer())
	return s
}
