package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/projection"
)

// databaseURLVar is the environment variable with the Postgres URL of the application role.
const databaseURLVar = "CTXFLOW_DATABASE_URL"

// Exit codes of `ctxflow span rebuild`.
const (
	exitOK      = 0
	exitFailed  = 1
	exitPending = 2
	exitSignal  = 130
)

const maxBatchSize = 10000

// spanRebuildUsage is the help text of `ctxflow span rebuild`.
var spanRebuildUsage = fmt.Sprintf(`usage: ctxflow span rebuild [options]
  projects the ledger into span and its child tables.

  --environment <id>  only this environment
  --project <id>      only this project
  --all               project every chain again from its first event (default: chains behind their ledger head,
                      or written by another projection version, or with an unfinished run)
  --dry-run           list what would be rebuilt and write nothing
  --batch-size <n>    ledger events per transaction (default %d)

  exit code: 0 nothing is pending; 1 a chain failed; 2 no failure, but chains are still pending (another
             run handles them, or they keep being reset): run it again later; 130 stopped by a signal.
             A dry run exits 0.`, projection.DefaultBatchSize)

// parseOptions reads the arguments after `span rebuild`; help is true for --help.
func parseOptions(args []string) (options projection.RebuildOptions, help bool, err error) {
	fs := flag.NewFlagSet("span rebuild", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var environment, project string
	fs.StringVar(&environment, "environment", "", "")
	fs.StringVar(&project, "project", "", "")
	fs.BoolVar(&options.All, "all", false, "")
	fs.BoolVar(&options.Dry, "dry-run", false, "")
	fs.IntVar(&options.BatchSize, "batch-size", projection.DefaultBatchSize, "")
	fs.BoolVar(&help, "help", false, "")
	if err := fs.Parse(args); err != nil {
		return options, false, err
	}
	if fs.NArg() > 0 {
		return options, false, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if options.BatchSize < 1 || options.BatchSize > maxBatchSize {
		return options, false, fmt.Errorf("--batch-size must be an integer from 1 to %d", maxBatchSize)
	}
	if environment != "" {
		options.Environment = &environment
	}
	if project != "" {
		options.Project = &project
	}
	return options, help, nil
}

// report prints the totals of a run and the chains it left pending.
func report(out, errOut io.Writer, summary projection.RebuildSummary, dry bool, elapsed time.Duration) {
	seconds := elapsed.Seconds()
	rate := ""
	if seconds > 0 && !dry {
		rate = fmt.Sprintf(" (%d events/s)", int64(float64(summary.Events)/seconds+0.5))
	}
	written, verb, stopped := "", "rebuilt", ""
	if dry {
		verb = "would rebuild"
	} else {
		written = fmt.Sprintf(", %d span rows written", summary.Spans)
	}
	if summary.Stopped {
		stopped = " Stopped early."
	}
	say(out, "span rebuild: %s %d chain(s), %d events%s in %.1f s%s.%s\n", verb, summary.Chains, summary.Events, written, seconds, rate, stopped)
	if summary.Failed > 0 {
		say(errOut, "span rebuild: %d chain(s) failed.\n", summary.Failed)
	}
	if summary.Unsettled > 0 {
		say(out, "span rebuild: %d chain(s) pending again after being rebuilt, left alone (something else resets them).\n", summary.Unsettled)
	}
	if summary.Pending > 0 && !dry {
		say(out, "span rebuild: %d chain(s) still pending (%d failed, %d left alone, the rest handled by another run).\n",
			summary.Pending, summary.Failed, summary.Unsettled)
	}
}

// runSpanRebuild is the `ctxflow span rebuild` subcommand: it returns the exit code. ctx is cancelled by a signal; the run
// then stops after the current batch.
func runSpanRebuild(ctx context.Context, args []string, getenv func(string) string, out, errOut io.Writer) int {
	options, help, err := parseOptions(args)
	if err != nil {
		say(errOut, "span rebuild: %s\n%s\n", errorLine(err), spanRebuildUsage)
		return exitFailed
	}
	if help {
		say(out, "%s\n", spanRebuildUsage)
		return exitOK
	}
	url := strings.TrimSpace(getenv(databaseURLVar))
	if url == "" {
		say(errOut, "span rebuild: %s is not set (Postgres URL of the ctxflow_app role).\n", databaseURLVar)
		return exitFailed
	}
	pool, err := db.Open(ctx, db.Config{URL: url})
	if err != nil {
		say(errOut, "span rebuild: %s\n", strings.ReplaceAll(errorLine(err), url, "<url>"))
		return exitFailed
	}
	defer pool.Close()
	svc := projection.NewService(pool, slog.New(slog.DiscardHandler))
	started := time.Now()
	summary, err := svc.Rebuild(ctx, options, projection.RebuildHooks{
		Info:  func(line string) { say(out, "%s\n", line) },
		Error: func(line string) { say(errOut, "span rebuild: %s\n", line) },
	})
	if err != nil {
		say(errOut, "span rebuild: %s\n", strings.ReplaceAll(errorLine(err), url, "<url>"))
		return exitFailed
	}
	report(out, errOut, summary, options.Dry, time.Since(started))
	switch {
	case summary.Stopped:
		say(errOut, "span rebuild: stopped by a signal after the current batch (run it again to continue).\n")
		return exitSignal
	case summary.Failed > 0:
		return exitFailed
	case summary.Pending > 0 && !options.Dry:
		return exitPending
	}
	return exitOK
}

// say writes a formatted line to w; a write error of the terminal has no use here.
func say(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

// errorLine is the first line of an error: no query, no stack trace.
func errorLine(err error) string {
	line, _, _ := strings.Cut(err.Error(), "\n")
	return line
}
