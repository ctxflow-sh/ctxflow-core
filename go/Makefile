# Go gates. CI runs `make check`. The linters live in their own module (tools.mod),
# so they stay out of the dependencies of the binary.
.PHONY: build fmt lint lint-bin vuln quality test sqlc sqlc-check jet check

build:
	go build ./...
	go build -tags testbuild ./...

# golangci-lint with the `layers` analyzer (tools/layers) built in as a module plugin (.custom-gcl.yml). The build takes
# about 30 s, so bin/ keeps a stamp with the hash of its inputs and rebuilds only when it changes (CI caches bin/).
LINT := ./bin/custom-gcl
LINT_INPUTS := .custom-gcl.yml tools.mod tools/layers/go.mod tools/layers/go.sum $(sort $(wildcard tools/layers/*.go))
LINT_STAMP := $(shell cat $(LINT_INPUTS) | sha256sum | cut -d' ' -f1)

lint-bin:
	@if [ "$$(cat bin/.stamp 2>/dev/null)" != "$(LINT_STAMP)" ] || [ ! -x $(LINT) ]; then \
		go tool -modfile=tools.mod golangci-lint custom && echo "$(LINT_STAMP)" > bin/.stamp; \
	fi

fmt: lint-bin
	$(LINT) fmt ./...

# The second run lints the files behind the testbuild tag; tools/quality rejects every other build constraint.
lint: lint-bin
	go vet ./...
	go vet -tags testbuild ./...
	(cd tools/layers && go vet ./... && go test ./...)
	$(LINT) fmt --diff ./...
	$(LINT) run ./...
	$(LINT) run --build-tags testbuild ./...

vuln:
	go tool -modfile=tools.mod govulncheck ./...

quality:
	go run ./tools/quality

test:
	go test ./...
	go test -tags testbuild ./...

# sqlc: static SQL (internal/<module>/queries.sql -> *_sqlc.go). Needs no database.
sqlc:
	go tool -modfile=tools.mod sqlc generate
	go tool -modfile=tools.mod sqlc vet

# Fails when the generated code is stale, a *_sqlc.go file is not one that sqlc generates, or a query breaks a vet rule.
sqlc-check:
	go run ./tools/sqlccheck
	go tool -modfile=tools.mod sqlc vet

# go-jet: typed table and column names for dynamic SQL, generated from a LIVE migrated database (unlike sqlc).
# CTXFLOW_JET_DSN is a postgres URL with sslmode=disable. The output is committed; rerun after a migration.
CTXFLOW_JET_DSN ?= postgres://ctxflow:ctxflow@localhost:5432/ctxflow?sslmode=disable
jet:
	rm -rf internal/platform/db/jet
	go tool -modfile=tools.mod jet -skip-model -dsn="$(CTXFLOW_JET_DSN)" -schema=public -path=internal/platform/db/jet

check: build lint vuln quality sqlc-check test
