//go:build integration

package organizations

import (
	"os"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func TestMain(m *testing.M) { os.Exit(harness.Run(m)) }
