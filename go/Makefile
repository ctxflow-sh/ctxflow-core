# Go gates. CI runs `make check`. The linters live in their own module (tools.mod) and the ratchet in tools/quality (its own go.mod),
# so they stay out of the dependencies of the binary.
.PHONY: build spa notices fmt lint lint-bin vuln quality quality-update human-check test integration upgrade sqlc sqlc-check migration-check migration-lock jet demo-sample demo-sample-check semconv-sync shared-gen shared-check hub-gen hub-check check release

# spa copies the built web app (`pnpm exec vite build` in the repository root: dist/app) and public/ into the package that
# go:embed reads, so the next `go build` ships it. `check` does not need it: a build without it embeds a placeholder.
spa:
	rm -rf internal/spa/web/*
	cp -r ../dist/app/. internal/spa/web/
	cp -r ../public/. internal/spa/web/

# notices writes ../dist/THIRD_PARTY_NOTICES.txt (the file the image serves at /third-party-notices.txt): the Go modules of the
# binary and the npm packages of the web app (a separate build with hidden source maps, which list them). Needs `pnpm install`.
notices:
	cd .. && pnpm exec vite build --sourcemap hidden --outDir ../dist/notices-web
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -o bin/ctxflow-notices ./cmd/ctxflow
	cd tools/notices && go run . -binary ../../bin/ctxflow-notices -maps ../../../dist/notices-web -npm-root ../../.. -licenses ../../../licenses -out ../../../dist/THIRD_PARTY_NOTICES.txt

# release builds the assets of a GitHub Release (binaries per platform, the self-hosting kit, SHA256SUMS) into OUT and the
# release notes into OUT/../release-notes.md. The release workflow runs this same target. OUT is relative to the repository root.
#   make -C go release VERSION=0.7.0 [OUT=dist/release]   (Linux: the script needs GNU tar and coreutils)
OUT ?= dist/release
RELEASE_OUT = $(if $(filter /%,$(OUT)),$(OUT),../$(OUT))
release:
	$(if $(VERSION),,$(error VERSION is required, for example: make release VERSION=0.7.0))
	mkdir -p "$(RELEASE_OUT)"
	../scripts/release-notes.sh "$(VERSION)" > "$(RELEASE_OUT)/../release-notes.md"
	../scripts/release-dist.sh "$(VERSION)" "$(RELEASE_OUT)"

build:
	go build ./...
	go build -tags testbuild ./...

# golangci-lint with the `layers` analyzer (tools/layers) built in as a module plugin (.custom-gcl.yml). The build takes
# about 30 s, so bin/ keeps a stamp with the hash of its inputs and rebuilds only when it changes (CI caches bin/).
LINT := ./bin/custom-gcl
LINT_INPUTS := .custom-gcl.yml tools.mod tools/layers/go.mod tools/layers/go.sum $(sort $(wildcard tools/layers/*.go tools/layers/naming/*.go))
LINT_STAMP := $(shell cat $(LINT_INPUTS) | sha256sum | cut -d' ' -f1)

lint-bin:
	@if [ "$$(cat bin/.stamp 2>/dev/null)" != "$(LINT_STAMP)" ] || [ ! -x $(LINT) ]; then \
		go tool -modfile=tools.mod golangci-lint custom && echo "$(LINT_STAMP)" > bin/.stamp; \
	fi

fmt: lint-bin
	$(LINT) fmt ./...

# The second run lints the files behind the testbuild tag; tools/quality rejects every other build constraint. go/integration is
# its own module (the integration suite and the license stub, see its doc.go and .golangci.yml, which is the core one without the layers analyzer), so the runs above skip it: it is vetted, checked
# for formatting and linted here, from its own directory, with the same configuration.
lint: lint-bin
	go vet ./...
	go vet -tags testbuild ./...
	(cd integration && go vet -tags integration ./... && go vet -tags upgrade ./upgrade/)
	(cd tools/layers && go vet ./... && go test ./...)
	(cd tools/quality && go vet ./...)
	$(LINT) fmt --diff ./...
	$(LINT) run ./...
	$(LINT) run --build-tags testbuild ./...
	(cd integration && ../$(LINT) fmt --diff ./... && ../$(LINT) run --build-tags integration ./... && ../$(LINT) run --build-tags upgrade ./upgrade/)

vuln:
	go tool -modfile=tools.mod govulncheck ./...

quality:
	(cd tools/quality && go run . -root ../..)

# Lowers the baseline of every metric that fell; a rise still fails.
quality-update:
	(cd tools/quality && go run . -root ../.. -update)

# Readable domain names: the humannames analyzer (taxonomy codes and numbered variants in Go names,
# file names, typographic or invisible characters) through go vet, and the same rules for the names in queries*.sql.
# It fails on any hit; `check` runs it.
HUMANCHECK_FLAGS := -tags testbuild
human-check:
	mkdir -p bin
	(cd tools/layers && go build -o ../../bin/humancheck ./cmd/humancheck)
	go vet -vettool=./bin/humancheck ./... && go vet $(HUMANCHECK_FLAGS) -vettool=./bin/humancheck ./...
	(cd tools/quality && go run . -root ../.. -human)

test:
	go test ./...
	go test -tags testbuild ./...

# The integration suite (go/integration, its own module): Postgres, the binary and the migrations are set up once, then every package runs
# in parallel on its own database. Not part of `check`: it needs Docker and takes minutes. One package alone: see integration/doc.go.
integration:
	cd integration && go run ./cmd/itrun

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

# The sample data of the demo agent: deterministic synthetic OTLP spans, gzipped, at internal/demosample. `demo-sample`
# regenerates the file; `demo-sample-check` fails when the file does not match what the generator produces. Neither is part of `check`.
# Copies the generated semantic conventions and the SDK conformance goldens from ctxflow-edge: internal/semconv (generated.go,
# attributes.schema.json, VERSION) and ../tests/fixtures/conformance. ARGS is `<ref>` (read from GitHub with `gh`) or
# `-local <path> [-ref <ref>]` (a local checkout, read from git at the ref). Not part of `check`.
semconv-sync:
	go run ./tools/semconvsync $(ARGS)

demo-sample:
	go run ./tools/demosample

demo-sample-check:
	go run ./tools/demosample -check

# The migration rules (tools/migrationcheck): CREATE INDEX CONCURRENTLY on big tables, annotations on destructive DDL and ledger
# writes, and the hash lock of released migrations. `migration-lock` adds the hashes of new migrations to the lock (at release);
# it never rewrites an entry.
migration-check:
	go run ./tools/migrationcheck

migration-lock:
	go run ./tools/migrationcheck -update

# shared/generated: the TypeScript the web app takes from Go (the role permission matrix and the error-code catalogue). `shared-check`
# fails when the files differ from what the generator writes, like `sqlc-check`.
shared-gen:
	go run ./tools/sharedgen

shared-check:
	go run ./tools/sharedgen -check

# internal/platform/hub: the client of the ctxflow hub, generated by oapi-codegen from the committed openapi.json, a copy
# of the hub's document cut to the operations the core calls. HUB_OPENAPI=<full document> replaces that copy first (a
# relative path is relative to go/). `hub-check` fails when the copy or the client differs from what `hub-gen` writes.
hub-gen:
	go run ./tools/hubgen $(if $(HUB_OPENAPI),-from "$(HUB_OPENAPI)")

hub-check:
	go run ./tools/hubgen -check

check: build lint vuln quality human-check sqlc-check shared-check hub-check migration-check test

# The upgrade test (go/integration/upgrade): the image of the previous release upgraded to the image under test on a database with
# data. Needs Docker and two local images (variables: README.md, the upgrade test). Not part of `integration`. The timeout is under the CI job's 30 minutes.
upgrade:
	cd integration && go test -tags upgrade ./upgrade/ -count=1 -timeout 25m -v
