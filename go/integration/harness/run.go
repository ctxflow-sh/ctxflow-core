package harness

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Test database URLs and the binary under test, set by Run before any test runs.
var (
	// runID is the id of the run whose template this package copies; package databases are named after it.
	runID string
	// AdminURL is the superuser URL of the package's own database: tests seed and read data with it (a superuser
	// bypasses RLS).
	AdminURL string
	// appURL is the ctxflow_app URL of the package's own database: the role the server runs as, subject to RLS.
	appURL string
	// testBinary is the built `ctxflow` binary.
	testBinary string
	// ownerURL is the URL of the owner role (it migrates) on the package's own database.
	ownerURL string

	adminPool *pgxpool.Pool
)

// Run is the body of the TestMain of every test package: `func TestMain(m *testing.M) { os.Exit(harness.Run(m)) }`.
//
// It makes sure a migrated stack exists and gives the package its own database, a copy of the run's migrated template, so
// packages never see each other's rows and may run in parallel. With CTXFLOW_IT_PREPARED set (cmd/itrun, the way a whole
// run goes: `make -C go integration`) the stack is the one in the CTXFLOW_IT_* variables and nothing is built or
// migrated here. Without it (one package run alone) the stack is set up here, and dropped at the end (the Postgres container stays).
func Run(m *testing.M) int {
	// An interrupt cancels the setup (its subprocesses stop and it removes what it started) and, later, runs the cleanup.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	st, err := stack(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "integration setup:", err)
		return 1
	}
	runID, templateDB = st.RunID, runDBName(st.RunID)
	pkgDB := pkgDBName(runID, uniqueSuffix())
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			dropDatabase(st.AdminURL, pkgDB)
			if st.Down != nil {
				st.Down()
			}
		})
	}
	defer cleanup()
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-ctx.Done():
			cleanup()
			os.Exit(130)
		case <-finished:
		}
	}()
	if err := copyDatabase(st.AdminURL, pkgDB, templateDB); err != nil {
		fmt.Fprintln(os.Stderr, "integration setup: package database:", err)
		return 1
	}
	AdminURL, appURL, testBinary = onDatabase(st.AdminURL, pkgDB), onDatabase(st.AppURL, pkgDB), st.Bin
	ownerURL = onDatabase(st.OwnerURL, pkgDB)
	if spaDir, err = writeSPAPlaceholder(); err != nil {
		fmt.Fprintln(os.Stderr, "integration setup:", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(spaDir) }()
	if adminPool, err = pgxpool.New(context.Background(), AdminURL); err != nil {
		fmt.Fprintln(os.Stderr, "integration setup: admin pool:", err)
		return 1
	}
	defer adminPool.Close()
	return m.Run()
}

// uniqueSuffix is a random suffix for a database name.
func uniqueSuffix() string {
	return strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
}

// stack returns the prepared stack of the environment, or sets one up (and then Down removes it).
func stack(ctx context.Context) (*Stack, error) {
	if os.Getenv("CTXFLOW_IT_PREPARED") == "" {
		return SetupStack(ctx)
	}
	admin, owner, app, external, err := externalURLs()
	if err != nil || !external {
		return nil, fmt.Errorf("CTXFLOW_IT_PREPARED needs CTXFLOW_IT_{ADMIN,OWNER,APP}_URL: %v", err)
	}
	runID := os.Getenv("CTXFLOW_IT_RUN")
	if runID == "" {
		return nil, errors.New("CTXFLOW_IT_PREPARED needs CTXFLOW_IT_RUN")
	}
	return &Stack{AdminURL: admin, OwnerURL: owner, AppURL: app, Bin: binaryPath(), RunID: runID}, nil
}
