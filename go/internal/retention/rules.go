package retention

// Batch sizes and run budgets of the sweeps. They bound one transaction and one run, so a big backlog goes on at the
// next runs and does not hold back the other organizations.
const (
	// textBatch is the span_text rows, and the scores, one transaction expires, and the contents it deletes.
	textBatch = 1000
	// textBatchesPerTenant is the batches one organization may run per run for its text.
	textBatchesPerTenant = 20
	// seqBatch is the rows of one table (span_text, span, score) one transaction deletes for a ledger cut.
	seqBatch = 1000
	// ledgerBatch is the ledger events one ctxflow_ledger_trim call deletes (the function allows up to 10000).
	ledgerBatch = 5000
	// ledgerBatchesPerTenant is the batches one organization may run per run for its ledger.
	ledgerBatchesPerTenant = 40
	// orphanStepsPerTenant is the pages of old scores one run examines per organization, seqBatch scores each. It is
	// apart from the ledger batches, so that a search through many scores does not hold back the ledger cuts.
	orphanStepsPerTenant = 40
)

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
