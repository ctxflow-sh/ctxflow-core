//go:build !testbuild

package testbuild

import "net/http"

// Enabled reports whether this binary is a test build.
const Enabled = false

// Routes mounts nothing in a default build.
func Routes(*http.ServeMux) {}
