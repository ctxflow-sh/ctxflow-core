//go:build integration

package versioncheck

import (
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// storedID is the shape of a stored ping_id: 32 random bytes, base64url without padding.
var storedID = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

func (f *suite) olderVersion(t *testing.T) {
	f.reset(t)
	s := f.start(t, oldVersion)
	instanceID := f.instanceID(t, s)
	if instanceID == "" {
		t.Fatal("the instance has no license instance id to compare with")
	}
	f.answerWith(t, outdatedAnswer())
	assertNoNotice(t, s, f.w.A.As(harness.RoleOwner))

	before := dbNow(t)
	run(t, s)

	calls := f.pings(t)
	if len(calls) != 1 {
		t.Fatalf("%d version checks, want 1; server output:\n%s", len(calls), s.Output())
	}
	harness.Equal(t, "fields of the request (AC-3)", calls[0].Fields, []string{"ping_id", "version"})
	harness.Equal(t, "version sent (AC-3)", calls[0].Body["version"], any(oldVersion))
	stored := row(t)
	harness.Equal(t, "ping_id sent and stored (AC-3)", calls[0].Body["ping_id"], any(stored.PingID))
	if !storedID.MatchString(stored.PingID) {
		t.Errorf("ping_id %q does not match %s", stored.PingID, storedID)
	}
	if strings.Contains(stored.PingID, instanceID) || strings.Contains(instanceID, stored.PingID) {
		t.Errorf("ping_id %q is tied to the license instance id %q (AC-3)", stored.PingID, instanceID)
	}

	harness.Equal(t, "checked_version (AC-4)", harness.Deref(t, stored.CheckedVersion, "checked_version"), oldVersion)
	var answer any
	harness.DecodeJSON(t, harness.Deref(t, stored.Answer, "answer"), &answer)
	harness.AssertJSONEqual(t, "answer (AC-4)", answer, harness.JSON(t, outdatedAnswer()))
	checkedAt := harness.Deref(t, stored.CheckedAt, "checked_at")
	if checkedAt.Before(before) || checkedAt.After(dbNow(t).Add(time.Second)) {
		t.Errorf("checked_at %v is not the time of the check, which started at %v", checkedAt, before)
	}

	n := harness.Only(t, f.notices(t, s), "notifications")
	harness.Equal(t, "kind (AC-5)", n.Kind, "version.security")
	harness.Equal(t, "title (AC-5)", n.Title, "Security update: upgrade to "+newVersion)
	harness.AssertTimeText(t, "createdAt is the publication of the release", n.CreatedAt, time.Unix(publishedAt, 0))
	harness.Equal(t, "version checks after the reads (AC-5: the read calls nobody)", len(f.pings(t)), 1)

	// Deleting the row makes a new id. One computed from the instance id, which stays, would come back the same.
	harness.Exec(t, `delete from version_check`)
	run(t, s)
	if renewed := row(t).PingID; renewed == stored.PingID {
		t.Errorf("ping_id %q is the same after the row was deleted (AC-3: not derived from the instance id)", renewed)
	}
	harness.Equal(t, "license instance id", f.instanceID(t, s), instanceID)
}

// instanceID is the license instance id, as the instance admin reads it.
func (f *suite) instanceID(t *testing.T, s *harness.Server) string {
	t.Helper()
	return harness.GetJSON[struct {
		InstanceID string `json:"instanceId"`
	}](t, s, f.w.A.As(harness.RoleOwner), "/api/v1/license").InstanceID
}

func (f *suite) runsInARow(t *testing.T) {
	f.reset(t)
	s := f.start(t, oldVersion)

	before := dbNow(t)
	run(t, s)
	assertNextTurn(t, before, 24*time.Hour, 25*time.Hour)
	first := row(t)
	run(t, s)
	res := s.CLIAsServer(t, "sweep", "version:check")
	if res.ExitCode != 0 {
		t.Errorf("ctxflow sweep version:check: exit %d\n%s%s", res.ExitCode, res.Stdout, res.Stderr)
	}

	harness.Equal(t, "version checks in one turn", len(f.pings(t)), 1)
	harness.Equal(t, "row after the runs with no turn", row(t), first)

	makeDue(t)
	before = dbNow(t)
	res = s.CLIAsServer(t, "sweep", "version:check")
	if res.ExitCode != 0 {
		t.Errorf("ctxflow sweep version:check: exit %d\n%s%s", res.ExitCode, res.Stdout, res.Stderr)
	}
	calls := f.pings(t)
	if len(calls) != 2 {
		t.Fatalf("%d version checks after a second turn by ctxflow sweep, want 2 (AC-1)", len(calls))
	}
	harness.Equal(t, "ping_id of the second check (AC-3)", calls[1].Body["ping_id"], calls[0].Body["ping_id"])
	assertNextTurn(t, before, 24*time.Hour, 25*time.Hour)
}

// runAtOnce asks every server several times, at the same moment, to run the job.
func runAtOnce(t *testing.T, servers ...*harness.Server) {
	t.Helper()
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 4 {
		for _, s := range servers {
			wg.Go(func() {
				<-start
				// The answer is not asserted: the test-build route reports a run that found the job running elsewhere as
				// failed. The requests received are what the rule is about.
				harness.Raw(t, s, http.MethodPost, "/api/_test/tasks/version:check", map[string]string{"Origin": s.BaseURL}, nil)
			})
		}
	}
	close(start)
	wg.Wait()
}

// twoServers shows the visible result of AC-2 with two servers, one request per turn, not how the turn is taken.
func (f *suite) twoServers(t *testing.T) {
	f.reset(t)
	first, second := f.start(t, oldVersion), f.start(t, oldVersion)

	for round := range 6 {
		// The first rounds start with no row at all, the others with a due turn.
		if round < 3 {
			harness.Exec(t, `delete from version_check`)
		} else {
			makeDue(t)
		}
		f.stub.Control(t, "/control/clear-requests", nil)
		before := dbNow(t)

		runAtOnce(t, first, second)

		if n := len(f.pings(t)); n != 1 {
			t.Errorf("round %d: %d version checks, want 1", round, n)
		}
		assertNextTurn(t, before, 24*time.Hour, 25*time.Hour)
	}
}

// startByActivity makes the job due and sends an authenticated request, which is what starts the jobs.
func (f *suite) startByActivity(t *testing.T, s *harness.Server) {
	t.Helper()
	harness.Exec(t, `update job_run set started_at = 'epoch' where name = 'version:check'`)
	f.notices(t, s)
}

func (f *suite) activityStartsCheck(t *testing.T) {
	f.reset(t)
	s := f.start(t, oldVersion)

	f.startByActivity(t, s)

	for deadline := time.Now().Add(20 * time.Second); len(f.pings(t)) == 0 && time.Now().Before(deadline); {
		time.Sleep(200 * time.Millisecond)
	}
	harness.Equal(t, "version checks started by the request", len(f.pings(t)), 1)
}

// assertNeverChecks tries every way the job starts and checks that nothing left the instance and nothing was stored.
func (f *suite) assertNeverChecks(t *testing.T, s *harness.Server) {
	t.Helper()
	f.startByActivity(t, s)
	// The answers of the two manual ways are not part of the rule: a job that is not registered may be unknown to both.
	harness.Raw(t, s, http.MethodPost, "/api/_test/tasks/version:check", map[string]string{"Origin": s.BaseURL}, nil)
	s.CLIAsServer(t, "sweep", "version:check")
	s.CLIAsServer(t, "sweep")
	// A job started by the request runs in the background: give it time to show.
	time.Sleep(5 * time.Second)

	harness.Equal(t, "version checks", len(f.pings(t)), 0)
	harness.Equal(t, "rows of version_check", len(rows(t)), 0)
	assertNoNotice(t, s, f.w.A.As(harness.RoleOwner))
}

func (f *suite) checkOff(t *testing.T) {
	f.reset(t)
	f.assertNeverChecks(t, f.start(t, oldVersion, "CTXFLOW_VERSION_CHECK", "off"))
}

func (f *suite) noVersion(t *testing.T) {
	f.reset(t)
	f.assertNeverChecks(t, f.start(t, ""))
}

// failure is one way a check fails.
type failure struct {
	name string
	// answer is the request to /control/version-check; nil stops the hub.
	answer map[string]any
	// nextLo and nextHi bound the time to the next turn.
	nextLo, nextHi time.Duration
}

// newerAnswer is a valid answer that differs from outdatedAnswer, so that storing it shows.
func newerAnswer() map[string]any {
	return map[string]any{
		"latest":   map[string]any{"version": "0.9.0", "published_at": publishedAt + 3600, "notes_url": "https://example.test/releases/0.9.0"},
		"outdated": true, "supported": false, "min_supported": "0.8.1", "advisories": []any{},
	}
}

func failures() []failure {
	plainNotes := newerAnswer()
	plainNotes["latest"] = map[string]any{"version": "0.9.0", "published_at": publishedAt, "notes_url": "http://example.test/releases/0.9.0"}
	plainAdvisory := newerAnswer()
	plainAdvisory["advisories"] = []any{map[string]any{"severity": "high", "fixed_in": "0.9.0", "advisory_url": "http://example.test/advisories/third"}}
	limited := func(retryAfter int) map[string]any {
		return map[string]any{"status": 429, "body": map[string]any{"error": "rate_limited"}, "retry_after": retryAfter}
	}
	const day = 24 * time.Hour
	turn := func(name string, answer map[string]any) failure { return failure{name, answer, day, day + time.Hour} }
	return []failure{
		turn("the hub is down", nil),
		turn("500", map[string]any{"status": 500, "body": newerAnswer()}),
		turn("429 with no Retry-After", map[string]any{"status": 429, "body": map[string]any{"error": "rate_limited"}}),
		turn("429 with a Retry-After before the next turn", limited(60)),
		{"429 with a Retry-After after the next turn moves it there", limited(200_000), 200_000 * time.Second, 200_000 * time.Second},
		{"429 with a Retry-After of 100 days moves the turn 30 days at most", limited(8_640_000), 30 * day, 30 * day},
		turn("broken JSON", map[string]any{"raw": `{"latest":{"version":"0.9.0",`}),
		turn("a notes URL that is not https", map[string]any{"body": plainNotes}),
		turn("an advisory URL that is not https", map[string]any{"body": plainAdvisory}),
	}
}

// answerFields is what a failed check must leave alone.
func answerFields(r checkRow) checkRow {
	r.NextCheckAt = time.Time{}
	return r
}

func (f *suite) failedChecks(t *testing.T) {
	s := f.checkOld(t)
	stored, shown := answerFields(row(t)), f.notices(t, s)

	for _, c := range failures() {
		t.Run(c.name, func(t *testing.T) {
			want := 1
			if c.answer == nil {
				f.stub.Control(t, "/control/stop", nil)
				want = 0
			} else {
				f.stub.Control(t, "/control/version-check", c.answer)
			}
			defer f.stub.Start(t)
			f.stub.Control(t, "/control/clear-requests", nil)
			makeDue(t)
			before := dbNow(t)

			run(t, s)

			harness.Equal(t, "version checks", len(f.pings(t)), want)
			harness.Equal(t, "the last valid answer", answerFields(row(t)), stored)
			assertNextTurn(t, before, c.nextLo, c.nextHi)
			harness.Equal(t, "notifications", f.notices(t, s), shown)
		})
	}
	if out := s.Output(); strings.Contains(out, `"level":"error"`) {
		t.Errorf("a failed check logs below error level; server output:\n%s", out)
	}

	t.Run("the next turn takes a valid answer again", func(t *testing.T) {
		f.stub.Start(t)
		f.answerWith(t, newerAnswer())
		f.stub.Control(t, "/control/clear-requests", nil)
		makeDue(t)

		run(t, s)

		harness.Equal(t, "version checks", len(f.pings(t)), 1)
		n := harness.Only(t, f.notices(t, s), "notifications")
		harness.Equal(t, "kind", n.Kind, "version.unsupported")
		harness.Equal(t, "body", n.Body, "Upgrade to 0.9.0 to keep getting fixes.")
	})
}

func (f *suite) afterUpgrade(t *testing.T) {
	old := f.checkOld(t)
	harness.Equal(t, "notifications before the upgrade", len(f.notices(t, old)), 1)
	stored := row(t)
	f.stub.Control(t, "/control/clear-requests", nil)

	upgraded := f.start(t, newVersion)

	assertNoNotice(t, upgraded, f.w.A.As(harness.RoleOwner))
	harness.Equal(t, "row", row(t), stored)
	harness.Equal(t, "version checks", len(f.pings(t)), 0)
}

func (f *suite) access(t *testing.T) {
	s := f.checkOld(t)
	// The same database behind a server that lists no instance admin.
	noAdmin := f.start(t, oldVersion, "CTXFLOW_INSTANCE_ADMINS", "")
	stored := row(t)
	f.stub.Control(t, "/control/clear-requests", nil)
	seen := f.notices(t, s)
	harness.Equal(t, "notifications of the instance admin", len(seen), 1)

	t.Run("401 with no session", func(t *testing.T) {
		world := harness.SnapshotWorld(t, f.w)
		harness.AssertCode(t, harness.Raw(t, s, http.MethodGet, noticesPath, nil, nil), http.StatusUnauthorized, "UNAUTHORIZED")
		world.AssertUnchanged(t, f.w)
	})
	for _, c := range []struct {
		name       string
		server     *harness.Server
		credential harness.Credential
	}{
		{"admin of the organization", s, f.w.A.As(harness.RoleAdmin)},
		{"member of the organization", s, f.w.A.As(harness.RoleMember)},
		{"viewer of the organization", s, f.w.A.As(harness.RoleViewer)},
		{"owner of another organization", s, f.w.B.As(harness.RoleOwner)},
		{"owner of the organization when no instance admin is listed", noAdmin, f.w.A.As(harness.RoleOwner)},
	} {
		t.Run("nothing for the "+c.name, func(t *testing.T) {
			world := harness.SnapshotWorld(t, f.w)
			assertNoNotice(t, c.server, c.credential)
			world.AssertUnchanged(t, f.w)
		})
	}
	t.Run("the instance admin sees it in another organization", func(t *testing.T) {
		m := harness.SeedMember(t, f.w.B.Tenant, harness.MemberOpts{Role: harness.RoleViewer, Email: f.adminEmail})
		harness.Equal(t, "notifications", inboxOf(t, s, harness.Credential{Cookie: m.Cookie}), seen)
	})
	t.Run("the instance admin sees it with no active organization", func(t *testing.T) {
		token := harness.RandomToken(24)
		// By SQL: a session of the same user that has no active organization.
		harness.Exec(t, `insert into session (id, expires_at, token, updated_at, user_id)
			values ($1, now() + interval '1 day', $1, now(), $2)`, token, f.w.A.UserIDs[harness.RoleOwner])
		harness.Equal(t, "notifications", inboxOf(t, s, harness.Credential{Cookie: harness.SignSession(token)}), seen)
	})
	harness.Equal(t, "row", row(t), stored)
	harness.Equal(t, "version checks", len(f.pings(t)), 0)
}
