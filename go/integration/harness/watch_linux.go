package harness

import (
	"syscall"
	"testing"
)

// WatchOpens watches the file at path, which must exist, and returns a function that reports whether any process has
// opened it since. It is true once per batch of opens.
func WatchOpens(t testing.TB, path string) (opened func() bool) {
	t.Helper()
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		t.Fatalf("inotify: %v", err)
	}
	t.Cleanup(func() {
		if err := syscall.Close(fd); err != nil {
			t.Errorf("close the watch: %v", err)
		}
	})
	if _, err := syscall.InotifyAddWatch(fd, path, syscall.IN_OPEN); err != nil {
		t.Fatalf("watch %s: %v", path, err)
	}
	events := make([]byte, 4096)
	return func() bool {
		// A read with no event fails with EAGAIN and gives no bytes.
		n, err := syscall.Read(fd, events)
		return err == nil && n > 0
	}
}
