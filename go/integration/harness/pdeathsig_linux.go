package harness

import (
	"os/exec"
	"syscall"
)

// killWithParent makes the kernel kill the child when the test process dies, so a crash or a timeout leaves no server behind.
func killWithParent(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
