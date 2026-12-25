package harness

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// ClientProcess is a client command that runs while the test acts, for a command that waits for something.
type ClientProcess struct {
	cmd            *exec.Cmd
	stdout, stderr tailBuffer
	// exited is closed when the process is gone and all its output is read; err is what waiting for it gave.
	exited chan struct{}
	err    error
}

// StartClient starts `ctxflow <args>` as RunClient does, without waiting for it. The process is killed when the test
// ends, however it ends.
func StartClient(t testing.TB, env map[string]string, args ...string) *ClientProcess {
	t.Helper()
	p := &ClientProcess{cmd: exec.CommandContext(context.Background(), testBinary), exited: make(chan struct{})}
	p.cmd.Args = append(p.cmd.Args, args...)
	p.cmd.Env = clientEnv(t, env, args)
	p.cmd.Stdout, p.cmd.Stderr = &p.stdout, &p.stderr
	killWithParent(p.cmd)
	if err := p.cmd.Start(); err != nil {
		t.Fatalf("start ctxflow: %v", err)
	}
	go func() {
		p.err = p.cmd.Wait()
		close(p.exited)
	}()
	t.Cleanup(func() {
		// Kill fails only when the process has already ended.
		_ = p.cmd.Process.Kill()
		<-p.exited
	})
	return p
}

// Stderr is what the process has written to its standard error so far.
func (p *ClientProcess) Stderr() string { return p.stderr.String() }

// Exited reports whether the process has ended.
func (p *ClientProcess) Exited() bool {
	select {
	case <-p.exited:
		return true
	default:
		return false
	}
}

// Suspend freezes the process: it does nothing more, and its connections stay open, until it is killed.
func (p *ClientProcess) Suspend(t testing.TB) {
	t.Helper()
	if err := p.cmd.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatalf("suspend ctxflow: %v", err)
	}
}

// Kill ends the process at once, as a crash does, and returns when it is gone.
func (p *ClientProcess) Kill(t testing.TB) {
	t.Helper()
	if err := p.cmd.Process.Kill(); err != nil {
		t.Fatalf("kill ctxflow: %v", err)
	}
	<-p.exited
}

// Wait waits for the process to end and returns its outcome. It fails the test when it is still running after timeout.
func (p *ClientProcess) Wait(t testing.TB, timeout time.Duration) CLIResult {
	t.Helper()
	select {
	case <-p.exited:
	case <-time.After(timeout):
		t.Fatalf("ctxflow is still running after %s; stderr:\n%s", timeout, p.Stderr())
	}
	var exit *exec.ExitError
	if p.err != nil && !errors.As(p.err, &exit) {
		t.Fatalf("wait for ctxflow: %v", p.err)
	}
	return CLIResult{ExitCode: p.cmd.ProcessState.ExitCode(), Stdout: p.stdout.String(), Stderr: p.stderr.String()}
}
