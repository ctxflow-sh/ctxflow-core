//go:build testbuild

package testbuild

import "net/http"

// Enabled reports whether this binary is a test build.
const Enabled = true

// Routes mounts the test-only routes on mux.
func Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/_test/ping", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
}
