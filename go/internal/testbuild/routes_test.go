package testbuild

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The test routes exist if and only if the binary is built with -tags testbuild.
func TestRoutesFollowTheBuildTag(t *testing.T) {
	mux := http.NewServeMux()
	Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/_test/ping", nil))
	want := http.StatusNotFound
	if Enabled {
		want = http.StatusOK
	}
	if rec.Code != want {
		t.Fatalf("GET /api/_test/ping = %d, want %d (Enabled=%v)", rec.Code, want, Enabled)
	}
}
