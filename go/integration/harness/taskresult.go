package harness

import (
	"testing"
)

// RunTask runs the job name once through the test-build route and returns the result it answers with, decoded into a T
// (the route answers {"result": ...}). The route runs the job twice and answers with the last run, so a count of what
// the run that did the work changed is not observable: assert the effect in the database.
func RunTask[T any](t testing.TB, s *Server, name SweepTask) T {
	t.Helper()
	r := testPost(t, s, "/api/_test/tasks/"+string(name)).RequireStatus(t, 200)
	return Decode[struct {
		Result T `json:"result"`
	}](t, r).Result
}
