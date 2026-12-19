// Command itrun runs the integration suite once over all its packages: it makes sure Postgres runs, builds the binary and
// migrates the run's template database once (harness.SetupStack), and drops the run's databases at the end (the Postgres
// container stays). It runs `go test -tags integration` in two phases with that stack in the environment: first every
// package in parallel (arguments go to `go test`; the default is -timeout 60m -count=1 ./...), then, one at a time, the
// cases marked with harness.Serial, which the first phase skipped because their assertions are bound in time.
//
// Usage (from go/integration): go run ./cmd/itrun [go test arguments]
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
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
	list, err := os.CreateTemp("", "ctxflow-it-serial-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "itrun:", err)
		return 1
	}
	defer func() { _ = os.Remove(list.Name()) }()
	_ = list.Close()
	env := append(st.Env(), "CTXFLOW_IT_SERIAL_LIST="+list.Name())
	args := os.Args[1:]
	if len(args) == 0 {
		args = []string{"-timeout", "60m", "-count=1", "./..."}
	}
	code := goTest(ctx, "", append(env, "CTXFLOW_IT_PHASE=parallel"), args...)
	if ctx.Err() != nil {
		return code
	}
	cases, err := serialCases(list.Name())
	if err != nil {
		fmt.Fprintln(os.Stderr, "itrun:", err)
		return 1
	}
	if len(cases) > 0 {
		fmt.Fprintf(os.Stderr, "itrun: serial phase: %d case(s), one at a time\n", len(cases))
	}
	for _, c := range cases {
		serial := goTest(ctx, c.dir, append(env, "CTXFLOW_IT_PHASE=serial"), "-timeout", "60m", "-count=1", "-v", "-run", c.pattern, ".")
		if code == 0 {
			code = serial
		}
	}
	return code
}

// goTest runs `go test -tags integration args...` (in dir when it is not empty) and returns its exit code. The
// interrupt of ctx is passed on to it.
func goTest(ctx context.Context, dir string, env []string, args ...string) int {
	cmd := exec.CommandContext(context.Background(), "go", "test", "-tags", "integration")
	cmd.Args = append(cmd.Args, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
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

// serialCase is one case of the serial phase: the package directory and the -run pattern that selects exactly it.
type serialCase struct{ dir, pattern string }

// serialCases reads the list the parallel phase wrote (lines "dir<TAB>test name"), without repeats.
func serialCases(path string) ([]serialCase, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(filepath.Base(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	var out []serialCase
	seen := map[string]bool{}
	for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		dir, name, ok := strings.Cut(line, "\t")
		if !ok || seen[line] {
			continue
		}
		seen[line] = true
		parts := strings.Split(name, "/")
		for i, p := range parts {
			parts[i] = "^" + regexp.QuoteMeta(p) + "$"
		}
		out = append(out, serialCase{dir: dir, pattern: strings.Join(parts, "/")})
	}
	return out, nil
}
