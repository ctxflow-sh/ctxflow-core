// Command itrun runs the integration suite once over all its packages: it makes sure Postgres runs, builds the binary and
// migrates the run's template database once (harness.SetupStack), runs `go test -tags integration` with that stack in
// the environment, and drops the run's databases at the end (the Postgres container stays). Each package then only copies the template into its own database
// (harness.Run). Arguments go to `go test`; the default is -timeout 60m -count=1 ./...
//
// Usage (from go/integration): go run ./cmd/itrun [go test arguments]
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func main() {
	os.Exit(run())
}

func run() int {
	// An interrupt during the setup stops its subprocesses and removes what it started; after it, the interrupt goes to `go test`.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	st, err := harness.SetupStack(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "itrun: setup:", err)
		return 1
	}
	defer st.Down()
	args := os.Args[1:]
	if len(args) == 0 {
		args = []string{"-timeout", "60m", "-count=1", "./..."}
	}
	cmd := exec.CommandContext(context.Background(), "go", "test", "-tags", "integration")
	cmd.Args = append(cmd.Args, args...)
	cmd.Env = append(os.Environ(), st.Env()...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "itrun:", err)
		return 1
	}
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-ctx.Done():
			_ = cmd.Process.Signal(syscall.SIGTERM)
		case <-finished:
		}
	}()
	if err := cmd.Wait(); err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			return exit.ExitCode()
		}
		fmt.Fprintln(os.Stderr, "itrun:", err)
		return 1
	}
	return 0
}
