//go:build testbuild

package versioncheck

import "strings"

// testVersion is the version a test run gives this build in CTXFLOW_TEST_VERSION; empty when none.
func testVersion(getenv func(string) string) string {
	return strings.TrimSpace(getenv("CTXFLOW_TEST_VERSION"))
}
