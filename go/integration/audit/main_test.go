//go:build integration

// Package audit tests the recording of admin actions into audit_event and the API that reads them. A mutation case
// asserts its response, the audit_event row read as the superuser, the row read back through the audit API and, where
// there is one, the GET of the object.
package audit

import (
	"os"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func TestMain(m *testing.M) { os.Exit(harness.Run(m)) }
