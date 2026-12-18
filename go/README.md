# ctxflow core in Go

## Parity with the TS core

The TS integration suite (`tests/integration`) is the safety net of the rewrite. It runs black-box over
HTTP against the Go binary, with the tests unchanged. `CTXFLOW_IT_SERVER` selects the server under test:
`ts` (default, the Nitro build) or `go`; any other value is an error.

```sh
pnpm test:parity                              # the files of go/parity.toml; fails if any test fails
pnpm test:parity --all                        # every integration file against Go: PASS/FAIL table, no gate
pnpm test:parity --file tests/integration/instance.test.ts   # one file
CTXFLOW_IT_SERVER=go pnpm test:integration    # the whole suite, plain vitest output
```

With `CTXFLOW_IT_SERVER=go` the global setup starts the Postgres stack as usual, then builds the binary
once with `go build -tags testbuild -o <path> ./cmd/ctxflow` (run from `go/`) and every test that starts a
server uses it with `serve` and the same environment as the Node server. The binary goes to
`go/bin/ctxflow` (override with `CTXFLOW_IT_GO_BIN`). Set `GOTMPDIR` and `GOCACHE` if `/tmp` is small.

A file enters `go/parity.toml` when it passes fully; the manifest is the gate that CI runs.

### Test build

`-tags testbuild` compiles in the test-only routes (`/api/_test/*`, the counterpart of
`CTXFLOW_TEST_BUILD=1` in the Nitro build), mounted by `internal/testbuild`. A default build has none of them.
