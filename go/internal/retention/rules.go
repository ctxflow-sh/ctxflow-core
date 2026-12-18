package retention

// Batch sizes and run budgets of the sweeps. They bound one transaction and one run, so a big backlog goes on at the
// next runs and does not hold back the other organizations.
const (
	// textBatch is the span_text rows one transaction expires.
	textBatch = 1000
	// textBatchesPerTenant is the batches one organization may run per run for its text.
	textBatchesPerTenant = 20
	// seqBatch is the rows of one table (span_text, span) one transaction deletes for a ledger cut.
	seqBatch = 1000
	// ledgerBatch is the ledger events one ctxflow_ledger_trim call deletes (the function allows up to 10000).
	ledgerBatch = 5000
	// ledgerBatchesPerTenant is the batches one organization may run per run for its ledger.
	ledgerBatchesPerTenant = 40
)

// rotate starts items at a position that changes with k (the minute of the run), so a run that is cut short does not
// always leave the same items at the end of the list unserved. The order of the rest is kept.
func rotate[T any](items []T, k int64) []T {
	if len(items) < 2 {
		return items
	}
	start := int(k % int64(len(items)))
	out := make([]T, 0, len(items))
	out = append(out, items[start:]...)
	return append(out, items[:start]...)
}

// budget is the batches an organization may still run in one run.
type budget struct{ left int }

// take spends one batch; false when none is left.
func (b *budget) take() bool {
	if b.left <= 0 {
		return false
	}
	b.left--
	return true
}
