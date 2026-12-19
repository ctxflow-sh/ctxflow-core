package db

import (
	"context"
	"fmt"
	"time"
)

// lockIdleTimeout is the idle_in_transaction_session_timeout of a lock transaction. The transaction sits idle for the
// whole run of the work it guards, so the server must not kill it mid-run. It is a ceiling for a run that hangs: the
// server then ends the session and the lock goes with it.
const lockIdleTimeout = 30 * time.Minute

// releaseTimeout bounds the end of a lock transaction, which runs after the work and must not hang on a lost connection.
const releaseTimeout = 5 * time.Second

// TryLock takes the advisory lock named key without waiting. ok is false when another holder has it.
//
// The lock is transaction-level and the transaction stays open, idle, on one dedicated connection until release is
// called, while the work uses other connections. Unlike a session-level lock, this is safe behind a transaction-mode
// pooler (PgBouncer, the pooled Neon URL): the pooler keeps one server connection for a whole transaction, and the lock ends
// with it, so it can never stay on a connection handed to another client. When the process dies, the transaction ends
// and the lock goes. A hung run is cut by idle_in_transaction_session_timeout (set locally to lockIdleTimeout).
func (p *Pool) TryLock(ctx context.Context, key string) (release func(), ok bool, err error) {
	tx, err := p.p.Begin(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("begin lock transaction: %w", err)
	}
	end := func() {
		ectx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
		defer cancel()
		// A failed rollback closes the connection (pgx), and the server ends the transaction with it.
		_ = tx.Rollback(ectx)
	}
	setting := fmt.Sprintf("SET LOCAL idle_in_transaction_session_timeout = %d", lockIdleTimeout.Milliseconds())
	if _, err := tx.Exec(ctx, setting); err != nil {
		end()
		return nil, false, fmt.Errorf("set lock timeout: %w", err)
	}
	const take = `SELECT pg_try_advisory_xact_lock(hashtextextended($1::text, 0))`
	if err := tx.QueryRow(ctx, take, key).Scan(&ok); err != nil || !ok {
		end()
		if err != nil {
			return nil, false, fmt.Errorf("take lock %q: %w", key, err)
		}
		return nil, false, nil
	}
	return end, true, nil
}
