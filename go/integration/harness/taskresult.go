package harness

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// RunTask runs the job name once through the test-build route and returns the result it answers with, decoded into a T
// (the route answers {"result": ...}). Every field of T must be present in the result, as the TS schema it replaces
// required. The route runs the job twice and answers with the last run, so a count of what the run that did the work
// changed is not observable: assert the effect in the database.
func RunTask[T any](t testing.TB, s *Server, name SweepTask) T {
	t.Helper()
	r := testPost(t, s, "/api/_test/tasks/"+string(name)).RequireStatus(t, http.StatusOK)
	envelope := Decode[struct {
		Result json.RawMessage `json:"result"`
	}](t, r)
	var fields map[string]json.RawMessage
	DecodeJSON(t, string(envelope.Result), &fields)
	for f := range reflect.TypeFor[T]().Fields() {
		tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if _, present := fields[tag]; !present {
			t.Errorf("task %s: no %q in the result %s", name, tag, envelope.Result)
		}
	}
	var result T
	DecodeJSON(t, string(envelope.Result), &result)
	return result
}
