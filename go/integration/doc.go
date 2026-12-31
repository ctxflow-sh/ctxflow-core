// Package integration is the black-box integration suite of the core. It starts the real binary (`ctxflow serve`, built
// with the testbuild tag) against a real Postgres and talks to it over HTTP, seeding and reading the database with SQL
// as the superuser. This package holds only this documentation; the tests are in the sub-packages.
//
// # Layout (it mirrors go/internal)
//
//	go/integration/harness/      shared helpers (a normal package): stack, server, seeding, world, contract check, builders
//	go/integration/<domain>/     one package of tests per domain, named as go/internal/<domain> (projects, environments,
//	                             apikeys, ingest, ledger, mcp, oauth, ...); a platform package uses its leaf name
//	                             (config, httpserver, ...)
//	go/integration/licensestub/  the license stub, a library for the tests and cmd/licensestub for the e2e
//	go/integration/cmd/itrun/    runs the whole suite on one stack
//	go/integration/upgrade/      the upgrade test (build tag upgrade, Docker images, not part of itrun): `make -C go upgrade`
//
// A test goes to the domain package it tests. A test file above about 1,500 lines is split by use case inside its
// package. Where each level of test lives: unit tests next to the code in go/internal, integration tests here in
// go/integration/<domain>, browser tests (Playwright, TypeScript) in tests/e2e.
//
// # Module and running
//
// go/integration is its own Go module: the test-only dependencies (kin-openapi, ...) stay out of the core's go.mod, and
// the module cannot import go/internal or go/cmd. There is no go.work: nothing in the core needs to see this module, and
// `go build ./...` and `go test ./...` in go/ skip it by construction. `make lint` in go/ vets, format-checks and lints it
// from its own directory with its own .golangci.yml (the core's without the `layers` analyzer, which is about the core's
// architecture); `make quality` ratchets its duplicate code (`dupl-integration`, tests included).
//
// The whole suite, on one stack set up once (Postgres, the binary, the migrations, a template database), with every
// package running in parallel on its own database (a copy of the template):
//
//	make -C go integration                # = cd go/integration && go run ./cmd/itrun   (go test arguments may follow)
//
// One package, or one test, alone (it sets up its own run database and drops it at the end):
//
//	cd go/integration && go test -tags integration ./httpserver/ -run 'TestHTTP' -count=1 -timeout 60m
//
// Always pass a long -timeout: a timeout kills the test process, and the servers it started die with it only because
// the harness asks the kernel to (Pdeathsig on Linux). Every _test.go file is behind the `integration` build tag, so a
// stray `go test ./...` without the tag does not start Docker.
//
// The database: with none of the CTXFLOW_IT_{ADMIN,OWNER,APP}_URL variables set, the suite uses one long-lived compose
// Postgres, the project ctxflow-it (a compose file the harness writes under the temp directory, the same from every
// worktree; 1000 connections; a port Docker picks; the roles come from docker/initdb/01-roles.sh, run inside it when they
// are missing). It is started when it is not running (a stopped one is started as it is, a running one is never touched,
// so nothing recreates it and no connection is cut) and never stopped or removed by the suite, so a run makes no Docker
// network change (a bridge or veth that appears or disappears makes Chromium abort its requests). Remove it by hand when
// you no longer need it, from the repository root: `docker compose -p ctxflow-it down -v`. With all three variables set
// (CI) that cluster is used instead; set only some of them and the suite fails.
//
// Every run (SetupStack) creates its own database it_run_<id> in that cluster, migrates it with the binary and uses it
// as the template: each package copies it into it_pkg_<id>_*, and the run drops all of them at the end. Runs in
// parallel (several shells, CI) never share a database. A run keeps a lease (an advisory lock held by its connection
// to the `postgres` database); the next setup drops the databases of runs whose lease is gone (a run that was killed
// hard). CTXFLOW_IT_GO_BIN names a prebuilt binary (relative to go/); otherwise each run builds its own,
// go/bin/ctxflow-it-<id> (with -tags testbuild), and removes it at the end. itrun sets CTXFLOW_IT_PREPARED and
// CTXFLOW_IT_RUN so that the packages do not set the stack up again. The web app is not built (that needs node): the
// servers serve a placeholder index.html from CTXFLOW_SPA_DIR, so the app routes answer as in production.
//
// # Dates
//
// A test never writes a calendar date: the suite must give the same result whatever day it runs. Build a date from the
// scenario day, forty days ago (harness.Day, harness.Date, harness.ScenarioDay, harness.SpanNanos), or from time.Now().
// Some reads window on the time a span was received, which is always now: give them a window that holds now, or align
// the receipt time with harness.AlignReceived.
//
// # Time-bound cases
//
// itrun runs every package in parallel, which loads the machine. A case whose assertion is a time bound starts with
// harness.Serial(t): the parallel phase skips it and records it, and itrun then runs only those cases, one at a time,
// in a final serial phase (the output says "serial phase"). A direct `go test` has no phases and runs the case
// normally. Never relax the bound of a case for the parallel load: mark it.
//
// # Writing tests
//
// A test file is named after what it tests (ingest_test.go). Every case is one subtest (t.Run) with the same intent
// and the same assertions as a user would check: status, error code, body values, DB side effects, a read back, and
// the tenant snapshot unchanged after a refusal. Write idiomatic Go: table-driven subtests for repeated shapes,
// helpers for repeated steps. Never copy a helper: extend the harness (the duplicate-code gate covers this module). The gate
// ignores the suite wiring, the statements `t.Run(name, s.method)` that only list the cases, so a plain list of t.Run is
// fine, also grouped in a t.Run whose closure holds only t.Run calls; a t.Run whose closure has any other statement is
// counted like any other code.
//
// The lint gate has no test exceptions (gocognit max 15, gosec, revive), and a TestX with many closures fails it. The
// pattern is a suite struct with one method per case, wired with t.Run (see httpserver/http_test.go):
//
//	type fooSuite struct {
//		s *harness.Server
//		w *harness.World
//	}
//
//	func TestFoo(t *testing.T) {
//		s := harness.StartServer(t)
//		f := &fooSuite{s: s, w: harness.SeedWorld(t, s)}
//		t.Run("does the thing -> 200", f.doesTheThing)
//	}
//
// Each package has a main_test.go with `func TestMain(m *testing.M) { os.Exit(harness.Run(m)) }`. The server and the world
// of a file are built once in its TestFoo. A mutation case asserts the response, the DB side effects (harness.Rows and
// harness.One, as the superuser) and a read back through the API; errors go through harness.AssertEnvelope; a body the
// spec describes goes through Resp.ValidateContract. A test that needs another database (EmptyInstance) opens its pool
// with EmptyInstance.Pool and passes it to the On variants (RowsOn, OneOn, ExecOn, SeedTenantOn, ...): there is no global
// redirect of the admin pool. Use t.Parallel only where the cases are independent. Do not use calls gosec flags (exec
// with variable arguments, os.ReadFile of a variable path: use os.Root) and no nolint directive.
//
// # Reading and asserting
//
// Before adding a helper, look for one that already does it. Each purpose has one helper:
//
//   - Read an answer: harness.OK (200, the body checked against go/openapi.json, decoded); OKExact is OK for a body the
//     test compares whole (a field the type does not name fails); GetJSON is a GET that requires 200 and decodes but
//     does not check the contract; Decode takes any status. A paged list: Paged (every item) or Pages (every page, when
//     the test asserts the pages themselves), both through OK.
//   - Compare: Equal (reflect.DeepEqual) for typed values; AssertJSONEqual for a decoded document that must match JSON
//     text exactly; AssertJSONMatches for a part of a document (an object may have more keys); AssertHas and AssertLacks
//     for the items of a list; AssertSubstring and AssertNoSubstring for a text that may be null.
//   - Pick from a list: Find (the first that matches), First, Only (exactly one), Select (all that keep), Pluck (one
//     field of each); Deref for a field that must not be null. Find fails when the item is missing: never put an
//     assertion inside a loop to look for it.
//
// The package imports nothing from go/internal or go/cmd: constants the server owns (roles, error codes) are written by
// hand, so the tests check the server against the specification.
package integration
