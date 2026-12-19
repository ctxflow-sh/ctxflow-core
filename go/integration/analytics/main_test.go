//go:build integration

package analytics

import (
	"os"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func TestMain(m *testing.M) { os.Exit(harness.Run(m)) }
