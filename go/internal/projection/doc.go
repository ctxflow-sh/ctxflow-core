// Package projection writes the span tables from the ledger: one `span` row per received span (per ledger seq) with
// its child rows, in the transaction of the append and, for chains that are behind or written by another version of
// this code, by the rebuild. The projection only unpacks: it never looks at another span and keeps no state. The
// reference is server/trace (the unpackers, trace.repo.ts and rebuild.service.ts).
package projection
