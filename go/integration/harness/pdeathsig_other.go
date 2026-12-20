//go:build !linux

package harness

import (
	"os/exec"
)

// killWithParent has no effect outside Linux.
func killWithParent(*exec.Cmd) {}
