// Command itrun runs the integration suite once over all its packages: it starts Postgres, builds the binary, migrates
// the database and makes the template once (harness.SetupStack), runs `go test -tags integration` with that stack in the
// environment, and removes everything at the end. Each package then only copies the template into its own database
// (harness.Run). Arguments go to `go test`; the default is -timeout 60m -count=1 ./...
//
// Usage (from go/integration): go run ./cmd/itrun [go test arguments]
package main

import (
	"context"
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
	st, err := harness.SetupStack()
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
	// Forward an interrupt to `go test`, which stops its packages; then teardown runs.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		for s := range sig {
			_ = cmd.Process.Signal(s)
		}
	}()
	if err := cmd.Wait(); err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return exit.ExitCode()
		}
		fmt.Fprintln(os.Stderr, "itrun:", err)
		return 1
	}
	return 0
}
