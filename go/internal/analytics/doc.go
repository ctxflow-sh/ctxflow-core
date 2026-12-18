// Package analytics holds the reads over the span ledger of one environment: the data views (index health, source
// freshness, records, deliveries, never retrieved) and the signal catalog they depend on. Port of server/analytics.
//
// Every read is computed at read time from `span` and its child tables, narrowed first by the chain key (tenant,
// project, environment) and the window, then aggregated. Nothing is stored.
package analytics
