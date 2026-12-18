# Go gates. CI runs `make check`. The linters live in their own module (tools.mod),
# so they stay out of the dependencies of the binary.
.PHONY: build fmt lint vuln quality test sqlc sqlc-check schema jet check

build:
	go build ./...

fmt:
	go tool -modfile=tools.mod golangci-lint fmt ./...

lint:
	go vet ./...
	go tool -modfile=tools.mod golangci-lint fmt --diff ./...
	go tool -modfile=tools.mod golangci-lint run ./...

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

# schema.sql is the schema source of sqlc: pg_dump --schema-only of a database migrated by the owner role.
# CTXFLOW_SCHEMA_URL is the owner URL of that database; pg_dump must be the version of the server or newer.
# The \restrict lines are random per dump and are removed so that the file is stable.
CTXFLOW_SCHEMA_URL ?= postgres://ctxflow:ctxflow@localhost:5432/ctxflow
schema:
	pg_dump --schema-only --no-owner --no-privileges "$(CTXFLOW_SCHEMA_URL)" | grep -v '^\\\(un\)\?restrict ' > internal/platform/db/schema.sql

# go-jet: typed table and column names for dynamic SQL, generated from a LIVE migrated database (unlike sqlc).
# CTXFLOW_JET_DSN is a postgres URL with sslmode=disable. The output is committed; rerun after a migration.
CTXFLOW_JET_DSN ?= postgres://ctxflow:ctxflow@localhost:5432/ctxflow?sslmode=disable
jet:
	rm -rf internal/platform/db/jet
	go tool -modfile=tools.mod jet -dsn="$(CTXFLOW_JET_DSN)" -schema=public -path=internal/platform/db/jet

check: build lint vuln quality sqlc-check test
