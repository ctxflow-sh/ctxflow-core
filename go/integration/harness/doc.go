// Package harness is what every integration test package shares: the Postgres stack and the binary under test, the
// server start helper, seeding, the two-organization world and tenant snapshots, the error envelope, the contract check
// against go/openapi.json, the OTLP builders and the license stub. See the doc.go of go/integration for the conventions.
package harness
