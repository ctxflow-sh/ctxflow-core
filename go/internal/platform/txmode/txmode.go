// Package txmode names the access of a transaction that has no tenant, so a call reads
// db.WithoutTenant(ctx, pool, txmode.Snapshot, fn) and not a bare true or false.
package txmode

// Mode is the access of a transaction.
type Mode bool

const (
	// ReadWrite is a plain transaction.
	ReadWrite Mode = false
	// Snapshot is a read-only REPEATABLE READ transaction: one consistent view for many reads.
	Snapshot Mode = true
)
