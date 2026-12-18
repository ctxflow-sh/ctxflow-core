// Command ctxflow is the ctxflow core.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/migrate"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "ctxflow:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: ctxflow migrate [up|status|adopt]")
	}
	switch args[0] {
	case "migrate":
		return migrate.Run(ctx, args[1:], getenv, out)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}
