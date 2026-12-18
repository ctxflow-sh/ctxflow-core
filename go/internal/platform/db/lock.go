package db

import (
	"context"
	"fmt"
	"time"
)

// unlockTimeout bounds the release of a lock, which runs after the work and must not hang on a lost connection.
const unlockTimeout = 5 * time.Second

// TryLock takes the session-level advisory lock named key without waiting. ok is false when another session holds it.
// The lock lives on one dedicated connection until release is called: use it for work that spans several transactions
// (a transaction-level lock would end with the first one). When the connection dies, Postgres drops the lock. The
// session needs a direct connection or a session-mode pooler: a transaction-mode pooler hands the session to other
// clients and loses the lock.
func (p *Pool) TryLock(ctx context.Context, key string) (release func(), ok bool, err error) {
	conn, err := p.p.Acquire(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("acquire connection for lock: %w", err)
	}
	const take = `SELECT pg_try_advisory_lock(hashtextextended($1::text, 0))`
	if err := conn.QueryRow(ctx, take, key).Scan(&ok); err != nil || !ok {
		conn.Release()
		if err != nil {
			return nil, false, fmt.Errorf("take lock %q: %w", key, err)
		}
		return nil, false, nil
	}
	release = func() {
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), unlockTimeout)
		defer cancel()
		var unlocked bool
		const drop = `SELECT pg_advisory_unlock(hashtextextended($1::text, 0))`
		if err := conn.QueryRow(uctx, drop, key).Scan(&unlocked); err != nil || !unlocked {
			// The session may still hold the lock: close it instead of returning it to the pool.
			_ = conn.Hijack().Close(uctx)
			return
		}
		conn.Release()
	}
	return release, true, nil
}
