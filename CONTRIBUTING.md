# Contributing to ctxflow-core

Thank you for your interest in ctxflow-core. This repository holds the ctxflow service: OTLP ingestion, the evidence ledger, the read model and analytics, the API, the control plane and the web UI.

## Before you start

- **Small fixes** (a bug, a typo, a missing test): open a pull request directly.
- **New features, API changes or changes to the data model** (tables, columns, indexes, migrations): open an issue first and describe the problem. A short discussion before the code saves work on both sides.
- **Security issues**: do not open a public issue. Follow [SECURITY.md](SECURITY.md).

Everyone who takes part follows the [Code of Conduct](https://github.com/ctxflow-sh/.github/blob/main/CODE_OF_CONDUCT.md).

## Licenses in this repository

This repository has two licenses. Check which one applies to the files you change:

| Files                                                                          | License                                     |
| ------------------------------------------------------------------------------ | ------------------------------------------- |
| Everything under an `ee/` directory, and every file whose name contains `.ee.` | [ctxflow Enterprise license](ee/LICENSE)    |
| Third-party components                                                         | Their own licenses ([licenses/](licenses/)) |
| Everything else                                                                | [Elastic License 2.0](LICENSE)              |

A contribution to files under the Enterprise license stays under that license.

## Contributor License Agreement (CLA)

Before we can merge your first pull request, you sign the [Individual Contributor License Agreement](cla/individual.md). You sign it once, and it covers all your later contributions. On your first pull request, a bot asks you to sign it with a comment.

You keep the copyright of your contribution. The CLA gives the licensor the right to distribute your contribution under the licenses of this repository, and under other license terms in the future. Without this right, the project could not keep the two licenses above, or change them.

If you contribute as part of your work, your employer may own your contribution. In that case, your employer signs the [Corporate Contributor License Agreement](cla/corporate.md) and lists you as an authorized contributor. Email [oscar@ctxflow.sh](mailto:oscar@ctxflow.sh) to arrange it.

## Set up and check your change

Requirements and the local setup are in [Run locally](README.md#run-locally). The layers of the Go server (services, repos, rules, errors) are in [go/ARCHITECTURE.md](go/ARCHITECTURE.md); the rules for contributors are in [AGENTS.md](AGENTS.md).

```sh
pnpm check              # lint, format, API client check, strict typecheck
make -C go check        # Go: build, vet, lint, vulnerabilities, quality ratchet, sqlc, generated shared files, migrations, tests
pnpm quality:ci         # duplication, docs, probable bugs, complexity, dead code, vulnerable dependencies
make -C go integration  # Go integration tests; needs Docker (see go/integration/doc.go)
pnpm test:e2e           # Playwright
```

`pnpm install` installs a Git pre-commit hook ([lefthook](https://lefthook.dev), `lefthook.yml`). On the staged files only, it formats them with Prettier (and with the golangci-lint formatters for Go) and re-stages them, then runs ESLint on the TypeScript and Vue files and golangci-lint on the Go packages you changed. It runs no tests; CI runs the full checks. In an emergency, skip it with `LEFTHOOK=0 git commit`.

A pull request is ready for review when `pnpm check` and `pnpm quality:ci` pass and the tests you touched pass. CI runs all of them.

- **Tests.** A fix comes with a test that fails without it. A feature comes with tests at the level where a user meets it: an end-to-end test, then an integration test, then a unit test only where the outer levels cannot reach the case.
- **API.** The HTTP API is declared in Go, next to each module (see [go/ARCHITECTURE.md](go/ARCHITECTURE.md), the HTTP contract layer). After a change, run `pnpm api:generate` to refresh `go/openapi.json` and the web app client; `pnpm check:api` fails when they are stale.
- **Database.** Write a new goose migration in `go/migrations` (see [go/README.md](go/README.md), Migrations) and never edit a migration that is already released. Agree data-model changes in an issue before you write them.
- **Versions.** Do not change the version in `package.json`. It is set when a release is prepared.
- **CHANGELOG.** Do not edit `CHANGELOG.md`. It is written when a release is prepared, from the merged pull requests.

## Branches and pull requests

- Fork the repository and create a branch from `staging`.
- Open the pull request against `staging`. `main` only receives releases.
- Keep one topic per pull request. Write the title and the commit messages in English, in the imperative ("Add the window picker to the tools page", not "Added …").
- Describe what changes and why, and how you checked it. For a UI change, add a screenshot.
