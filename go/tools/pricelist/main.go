// Command pricelist downloads the list prices of the models from the ctxflow hub, checks them as the server does and
// writes the file that a release carries (CTXFLOW_PRICE_LIST_FILE). CTXFLOW_HUB_URL changes the hub.
//
// Usage: go run ./tools/pricelist -out <file>
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/modelprices"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/config"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/hub"
)

func main() {
	out := flag.String("out", "", "the file to write")
	flag.Parse()
	if err := run(context.Background(), *out); err != nil {
		fmt.Fprintln(os.Stderr, "pricelist:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, out string) error {
	if out == "" {
		return errors.New("-out is required")
	}
	cfg, err := config.LoadHub()
	if err != nil {
		return err
	}
	client, err := hub.New(cfg.HubURL)
	if err != nil {
		return err
	}
	answer, err := client.ModelPrices(ctx, "")
	if err != nil {
		return err
	}
	list, err := modelprices.ParsePriceList(answer.Body)
	if err != nil {
		return err
	}
	// Readable by every user: it ships with the program.
	if err := modelprices.WriteListFile(out, answer.Body, 0o644); err != nil {
		return err
	}
	fmt.Printf("pricelist: %d prices checked at %s written to %s\n", list.Len(), list.CheckedAt.Format("2006-01-02T15:04:05Z"), out)
	return nil
}
