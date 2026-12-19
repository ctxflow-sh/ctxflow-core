package harness

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Test database URLs and the binary under test, set by Run before any test runs.
var (
	// AdminURL is the superuser URL of the package's own database: tests seed and read data with it (a superuser
	// bypasses RLS).
	AdminURL string
	// AppURL is the ctxflow_app URL of the package's own database: the role the server runs as, subject to RLS.
	AppURL string
	// BinaryPath is the built `ctxflow` binary.
	BinaryPath string

	adminPool *pgxpool.Pool
)

// Run is the body of the TestMain of every test package: `func TestMain(m *testing.M) { os.Exit(harness.Run(m)) }`.
//
// It makes sure a migrated stack exists and gives the package its own database, a copy of the migrated template, so
// packages never see each other's rows and may run in parallel. With CTXFLOW_IT_PREPARED set (cmd/itrun, the way a whole
// run goes: `make -C go integration`) the stack is the one in the CTXFLOW_IT_* variables and nothing is built or
// migrated here. Without it (one package run alone) the stack is set up here, and removed at the end.
func Run(m *testing.M) int {
	st, err := stack()
	if err != nil {
		fmt.Fprintln(os.Stderr, "integration setup:", err)
		return 1
	}
	pkgDB := "it_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	cleanup := func() {
		dropDatabase(st.AdminURL, pkgDB)
		if st.Down != nil {
			st.Down()
		}
	}
	defer cleanup()
	// An interrupted run still removes its database and its compose project.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		cleanup()
		os.Exit(130)
	}()
	if err := copyDatabase(st.AdminURL, pkgDB, templateDB); err != nil {
		fmt.Fprintln(os.Stderr, "integration setup: package database:", err)
		return 1
	}
	AdminURL, AppURL, BinaryPath = onDatabase(st.AdminURL, pkgDB), onDatabase(st.AppURL, pkgDB), st.Bin
	if SPADir, err = writeSPAPlaceholder(); err != nil {
		fmt.Fprintln(os.Stderr, "integration setup:", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(SPADir) }()
	if adminPool, err = pgxpool.New(context.Background(), AdminURL); err != nil {
		fmt.Fprintln(os.Stderr, "integration setup: admin pool:", err)
		return 1
	}
	defer adminPool.Close()
	return m.Run()
}

// stack returns the prepared stack of the environment, or sets one up (and then Down removes it).
func stack() (*Stack, error) {
	if os.Getenv("CTXFLOW_IT_PREPARED") == "" {
		return SetupStack()
	}
	admin, owner, app, external, err := externalURLs()
	if err != nil || !external {
		return nil, fmt.Errorf("CTXFLOW_IT_PREPARED needs CTXFLOW_IT_{ADMIN,OWNER,APP}_URL: %v", err)
	}
	return &Stack{AdminURL: admin, OwnerURL: owner, AppURL: app, Bin: binaryPath()}, nil
}
