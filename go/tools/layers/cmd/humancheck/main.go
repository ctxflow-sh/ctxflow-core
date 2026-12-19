// Command humancheck runs the humannames analyzer: `go vet -vettool=$(which humancheck) ./...` from the Go core.
package main

import (
	"golang.org/x/tools/go/analysis/singlechecker"

	"github.com/ctxflow-sh/ctxflow-core/go/tools/layers"
)

func main() { singlechecker.Main(layers.HumanNames) }
