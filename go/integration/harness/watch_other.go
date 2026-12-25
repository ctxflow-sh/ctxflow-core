//go:build !linux

package harness

import "testing"

// WatchOpens needs inotify: elsewhere it stops the test.
func WatchOpens(t testing.TB, _ string) (opened func() bool) {
	t.Helper()
	t.Fatal("this test watches a file and can only run on Linux")
	return nil
}
