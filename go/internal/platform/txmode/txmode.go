// Package txmode names the access of a transaction that has no tenant, so a call reads
// db.WithoutTenant(ctx, pool, txmode.Snapshot, fn) and not a bare true or false. It also marks the context of
// background work, which the request limits of the database layer do not apply to.
package txmode

import "context"

// Mode is the access of a transaction.
type Mode bool

const (
	// ReadWrite is a plain transaction.
	ReadWrite Mode = false
	// Snapshot is a read-only REPEATABLE READ transaction: one consistent view for many reads.
	Snapshot Mode = true
)

type backgroundKey struct{}

// Background marks ctx as the context of background work (a job run, a task that outlives its request). The database
// layer does not apply the request limits (statement and acquire timeouts) to a transaction opened with it.
func Background(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundKey{}, true)
}

// IsBackground reports whether ctx was marked with Background.
func IsBackground(ctx context.Context) bool {
	v, _ := ctx.Value(backgroundKey{}).(bool)
	return v
}
