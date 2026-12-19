//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Test database URLs and the binary under test, set by TestMain before any test runs.
var (
	// AdminURL is the superuser URL: tests seed and read data with it (a superuser bypasses RLS).
	AdminURL string
	// AppURL is the ctxflow_app URL: the role the server runs as, subject to RLS.
	AppURL string
	// BinaryPath is the built `ctxflow` binary.
	BinaryPath string

	adminPool *pgxpool.Pool
)

// TestMain brings the stack up once for the whole package (see setupStack) and tears it down at the end.
func TestMain(m *testing.M) {
	os.Exit(runSuite(m))
}

func runSuite(m *testing.M) int {
	st, err := setupStack()
	if err != nil {
		fmt.Fprintln(os.Stderr, "integration setup:", err)
		return 1
	}
	defer st.down()
	// An interrupted run still removes its compose project.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		st.down()
		os.Exit(130)
	}()
	AdminURL, AppURL, BinaryPath = st.adminURL, st.appURL, st.bin
	adminPool, err = pgxpool.New(context.Background(), AdminURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "integration setup: admin pool:", err)
		return 1
	}
	defer adminPool.Close()
	return m.Run()
}
