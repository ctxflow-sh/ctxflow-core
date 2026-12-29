package harness

import (
	"testing"
	"time"
)

// Notice is what a test reads of a notification of the centre when it only asks which one is there.
type Notice struct {
	Ref       string `json:"ref"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	CreatedAt string `json:"createdAt"`
}

// CheckVersion makes the hub stand-in answer with body and runs the version check of s now. It fails unless that
// answer was stored, and returns the time of the check.
func CheckVersion(t testing.TB, s *Server, hub *LicenseStub, body map[string]any) time.Time {
	t.Helper()
	hub.Control(t, "/control/version-check", map[string]any{"body": body})
	// The job counts as just run, so that no request starts it beside this run.
	Exec(t, `update job_run set started_at = now() where name = 'version:check'`)
	Exec(t, `update version_check set next_check_at = 'epoch'`)
	RunTaskUntil(t, s, TaskVersionCheck, func() bool { return true }, 1)
	var stored any
	DecodeJSON(t, One[string](t, `select answer::text from version_check`), &stored)
	AssertJSONEqual(t, "stored answer of the hub", stored, JSON(t, body))
	return *One[*time.Time](t, `select checked_at from version_check`)
}
