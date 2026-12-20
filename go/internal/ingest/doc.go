// Package ingest is OTLP/HTTP trace ingestion: it decodes a request (protobuf or JSON), checks it against the
// limits and the semantic conventions, splits content off the spans and appends the result to the ledger.
package ingest
