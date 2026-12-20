package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// lockIdleTimeout is the idle_in_transaction_session_timeout of a lock transaction. The transaction sits idle for the
// whole run of the work it guards, so the server must not kill it mid-run. It is a ceiling for a run that hangs: the
// server then ends the session and the lock goes with it.
const lockIdleTimeout = 30 * time.Minute

// releaseTimeout bounds the end of a lock transaction, which runs after the work and must not hang on a lost connection.
const releaseTimeout = 5 * time.Second

// TryLock takes the advisory lock named key without waiting. ok is false when another holder has it.
//
// The lock is transaction-level. The transaction stays open, idle, on a dedicated connection that is opened for this
// call, outside the app pool, and closed by release. The work the lock guards uses the pool, so the lock must not take
// one of its connections: a few jobs holding a connection each could leave the work with none. The connection uses a
// copy of the pool's connection config (same URL, TLS, runtime parameters). A transaction-level lock, unlike a
// session-level one, is safe behind a transaction-mode pooler (PgBouncer, a pooled connection URL): the pooler keeps one
// server connection for a whole transaction, and the lock ends with it, so it can never stay on a connection handed to
// another client. When the process dies, the connection and the lock go. A hung run is cut by
// idle_in_transaction_session_timeout (set locally to lockIdleTimeout).
func (p *Pool) TryLock(ctx context.Context, key string) (release func(), ok bool, err error) {
	conn, err := pgx.ConnectConfig(ctx, p.p.Config().ConnConfig.Copy())
	if err != nil {
		return nil, false, fmt.Errorf("connect for lock: %w", err)
	}
	end := func() {
		ectx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
		defer cancel()
		// Closing the connection ends the transaction on the server and frees the lock, even if a rollback fails.
		_ = conn.Close(ectx)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		end()
		return nil, false, fmt.Errorf("begin lock transaction: %w", err)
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
	return func() {
		ectx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
		defer cancel()
		_ = tx.Rollback(ectx)
		end()
	}, true, nil
}
