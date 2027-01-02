//go:build integration

// Package audit tests the recording of admin actions into audit_event. There is no read API yet, so each case asserts
// the response of the mutation, the audit_event row read as the superuser and, where there is one, the GET of the object.
package audit

import (
	"os"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func TestMain(m *testing.M) { os.Exit(harness.Run(m)) }
