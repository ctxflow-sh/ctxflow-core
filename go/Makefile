# Go gates. CI runs `make check`. The linters live in their own module (tools.mod),
# so they stay out of the dependencies of the binary.
.PHONY: build fmt lint lint-bin vuln quality test sqlc sqlc-check jet check

build:
	go build ./...

# golangci-lint with the `layers` analyzer (tools/layers) built in as a module plugin (.custom-gcl.yml). It is rebuilt
# only when the analyzer, the plugin file or the pinned version changes (CI caches bin/).
LINT := ./bin/custom-gcl
lint-bin: $(LINT)
$(LINT): .custom-gcl.yml tools.mod $(wildcard tools/layers/*.go) tools/layers/go.mod tools/layers/go.sum
	go tool -modfile=tools.mod golangci-lint custom

fmt: $(LINT)
	$(LINT) fmt ./...

lint: $(LINT)
	go vet ./...
	(cd tools/layers && go vet ./...)
	$(LINT) fmt --diff ./...
	$(LINT) run ./...

vuln:
	go tool -modfile=tools.mod govulncheck ./...

quality:
	go run ./tools/quality

test:
	go test ./...

# sqlc: static SQL (internal/<module>/queries.sql -> *_sqlc.go). Needs no database.
sqlc:
	go tool -modfile=tools.mod sqlc generate
	go tool -modfile=tools.mod sqlc vet

# Fails when the generated code is stale or a query breaks a vet rule.
sqlc-check:
	go tool -modfile=tools.mod sqlc diff
	go tool -modfile=tools.mod sqlc vet

# go-jet: typed table and column names for dynamic SQL, generated from a LIVE migrated database (unlike sqlc).
# CTXFLOW_JET_DSN is a postgres URL with sslmode=disable. The output is committed; rerun after a migration.
CTXFLOW_JET_DSN ?= postgres://ctxflow:ctxflow@localhost:5432/ctxflow?sslmode=disable
jet:
	rm -rf internal/platform/db/jet
	go tool -modfile=tools.mod jet -skip-model -dsn="$(CTXFLOW_JET_DSN)" -schema=public -path=internal/platform/db/jet

check: build lint vuln quality sqlc-check test
