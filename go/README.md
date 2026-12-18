# ctxflow core in Go

A rewrite of the core in Go. Structure, layers, libraries and gates: [ARCHITECTURE.md](ARCHITECTURE.md).

## Build and run

```sh
cd go
go build -o ctxflow ./cmd/ctxflow
CTXFLOW_DATABASE_URL=postgres://user:pass@localhost:5432/ctxflow ./ctxflow serve
curl localhost:3000/api/v1/health
curl localhost:3000/api/v1/openapi.json   # the public OpenAPI 3.1 document
```

`SIGINT` or `SIGTERM` stops the server: it stops accepting connections, lets in-flight requests finish (up to 25 s) and exits 0. The grace is 25 s, so the container stop grace must be longer; a second signal kills the process at once.

Health answers 503 when the database ping does not finish in 5 s (the Node server waits without limit).

## Environment

| Variable               | Default | Meaning                                        |
| ---------------------- | ------- | ---------------------------------------------- |
| `CTXFLOW_DATABASE_URL` | none    | Postgres URL of the application role. Required |
| `PORT` / `NITRO_PORT`  | `3000`  | Listen port (`NITRO_PORT` wins)                |
| `HOST` / `NITRO_HOST`  | all     | Listen interface (`NITRO_HOST` wins)           |

Every configuration problem is reported at once, and the process exits with a non-zero status.

## Checks

`make check` runs build, vet, lint, formatting, govulncheck, the quality ratchet and the tests.
