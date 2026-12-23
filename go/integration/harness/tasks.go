package harness

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

// SweepTask names a background job a test can run on demand.
type SweepTask string

// The jobs of the test-build route /api/_test/tasks/<name>.
const (
	// TaskPurgeSweep deletes what a project or organization delete left behind.
	TaskPurgeSweep SweepTask = "purge:sweep"
	// TaskLedgerSweep cuts the ledger of an environment at its retention.
	TaskLedgerSweep SweepTask = "ledger:sweep"
	// TaskTextSweep expires the stored text at its retention.
	TaskTextSweep SweepTask = "text:sweep"
	// TaskAuthSweep deletes expired authorization codes, long-expired refresh tokens and idle clients.
	TaskAuthSweep SweepTask = "auth:sweep"
	// TaskVersionCheck asks the license server about the running version, when its turn is due.
	TaskVersionCheck SweepTask = "version:check"
)

// testPost POSTs a test-build route with the Origin it expects.
func testPost(t testing.TB, s *Server, path string) Resp {
	t.Helper()
	return Raw(t, s, http.MethodPost, path, map[string]string{"Origin": s.BaseURL}, nil)
}

// RunTaskUntil runs the job name now until done holds: a sweep works in bounded steps, so one run may leave work
// for the next. It fails after maxRuns runs (10 when 0), so a sweep that never gets there fails the test.
func RunTaskUntil(t testing.TB, s *Server, name SweepTask, done func() bool, maxRuns int) {
	t.Helper()
	if maxRuns == 0 {
		maxRuns = 10
	}
	for run := 1; run <= maxRuns; run++ {
		if r := testPost(t, s, "/api/_test/tasks/"+url.PathEscape(string(name))); r.Status/100 != 2 {
			t.Fatalf("task %s -> %d", name, r.Status)
		}
		if done() {
			return
		}
	}
	t.Fatalf("%s did not finish in %d runs", name, maxRuns)
}

// StartTask starts one run of the job name and returns at once, for a case that acts while the job runs (for example
// while it waits for a lock that the case holds). The channel gets the outcome when the run ends.
func StartTask(s *Server, name SweepTask) <-chan error {
	done := make(chan error, 1)
	go func() {
		req, err := http.NewRequest(http.MethodPost, s.BaseURL+"/api/_test/tasks/"+url.PathEscape(string(name)), nil)
		if err != nil {
			done <- err
			return
		}
		req.Header.Set("Origin", s.BaseURL)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- err
			return
		}
		if res.StatusCode/100 != 2 {
			err = fmt.Errorf("task %s -> %d", name, res.StatusCode)
		}
		done <- errors.Join(err, res.Body.Close())
	}()
	return done
}

// WaitPurgeIdle waits until the background purge:sweep kicked by a delete has finished (nothing running, nothing
// queued), through the test-build route POST /api/_test/purge/idle.
func WaitPurgeIdle(t testing.TB, s *Server) {
	t.Helper()
	if r := testPost(t, s, "/api/_test/purge/idle"); r.Status/100 != 2 {
		t.Fatalf("purge idle -> %d", r.Status)
	}
}
