//go:build integration

// Package integration is the black-box integration suite of the core: it starts the real binary
// (`ctxflow serve`, built with the testbuild tag) against a real Postgres and talks to it over HTTP,
// seeding and reading the database with SQL as the superuser.
//
// Every file of the package is a _test.go file behind the `integration` build tag, so a plain
// `go test ./...` and `go build ./...` never see it. Run it with:
//
//	cd go && go test -tags integration ./integration/ -run 'TestWorld' -count=1
//
// The harness (the exported helpers) is split by concern:
//
//	main_test.go              TestMain: the Postgres stack, the binary build, the migration, the admin pool
//	harness_stack_test.go     compose, build and migrate (CTXFLOW_IT_{ADMIN,OWNER,APP}_URL, CTXFLOW_IT_GO_BIN)
//	harness_server_test.go    StartServer / StartRefused: run `ctxflow serve` with a chosen environment
//	harness_db_test.go        Exec, Rows, One: SQL as the superuser
//	harness_seed_test.go      SeedTenant, SeedMember, SeedEnvironment, SeedUser: rows and session cookies
//	harness_world_test.go     SeedWorld: two organizations with every credential; SnapshotTenant
//	harness_api_test.go       API, Raw, PostTraces, RunTaskUntil, ingest fixtures
//	harness_envelope_test.go  AssertEnvelope: the error envelope and the error-code catalogue
//	harness_openapi_test.go   Resp.ValidateContract against go/openapi.json, SpecOperations
//	harness_license_test.go   StartLicenseStub: the license-server stub and its control API
//	harness_instance_test.go  NewEmptyInstance: a copy of the database with no user
//	harness_otlp_test.go      OTLP/JSON builders: attributes, spans, steps, SpansBody
//	harness_golden_test.go    ReplayGolden: SDK conformance goldens as OTLP requests
//	harness_steps_test.go     StepsOf, EdgesOf: the step spans and their artifacts, read with SQL
//	harness_ref_test.go, harness_enduser_test.go, harness_whoami_test.go   StableRef, EndUserKeys, ParseWhoami
//
// Files named after a TypeScript test (world_test.go for world.test.ts) hold the ported tests; the harness files are
// prefixed harness_.
//
// The package imports nothing from go/internal or go/cmd: constants the server owns (roles, error codes)
// are written by hand here, so the tests check the server against the specification.
package integration
