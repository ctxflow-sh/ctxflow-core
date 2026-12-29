//go:build !testbuild

package versioncheck

// testVersion is empty in a production build: the branch that reads a test version does not exist.
func testVersion(func(string) string) string { return "" }
