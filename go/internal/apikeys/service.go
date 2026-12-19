package apikeys

import (
	"context"
	"sync"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

const (
	// rejectionTTL is how long a prefix whose rejection was sent to the database is not sent again.
	rejectionTTL = time.Minute
	// rejectionCacheMax bounds the memory of the prefixes remembered.
	rejectionCacheMax = 1000
)

// Service holds the use cases of the API keys of a project.
type Service struct {
	pool *db.Pool
	now  func() time.Time

	mu     sync.Mutex
	recent map[string]time.Time
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool) *Service {
	return &Service{pool: pool, now: time.Now, recent: map[string]time.Time{}}
}

// ResolveBearer resolves an `Authorization: Bearer <key>` header value to its key, or nil when it is absent,
// malformed, unknown or revoked. It does not touch last_used_at: callers use Touch.
func (s *Service) ResolveBearer(ctx context.Context, authorization string) (*Key, error) {
	secret, ok := BearerSecret(authorization)
	if !ok || !WellFormed(secret) {
		return nil, nil
	}
	var key *Key
	err := db.WithoutTenant(ctx, s.pool, txmode.ReadWrite, func(ctx context.Context, tx db.Unscoped) (err error) {
		key, err = resolveByHash(ctx, tx, secretbox.SHA256Hex(secret))
		return err
	})
	return key, err
}

// RecordRejection records that ingestion rejected authorization (401), when the request can be attributed to a key:
// the secret of a revoked key, or a prefix that names exactly one key with a wrong secret. The write only updates
// existing rows, at most once a minute per key, so an unauthenticated caller cannot create or flood anything. A
// malformed token and an unknown key never reach the database, and a key already sent in the last minute (in this
// process) is skipped. Callers do not wait for it and log a failure.
func (s *Service) RecordRejection(ctx context.Context, authorization string) error {
	secret, ok := BearerSecret(authorization)
	if !ok || !WellFormed(secret) {
		return nil
	}
	prefix := PrefixOf(secret)
	if !s.remember(prefix) {
		return nil
	}
	return db.WithoutTenant(ctx, s.pool, txmode.ReadWrite, func(ctx context.Context, tx db.Unscoped) error {
		return recordRejection(ctx, tx, secretbox.SHA256Hex(secret), prefix)
	})
}

// remember notes a prefix as sent and reports whether it was not sent in the last minute.
func (s *Service) remember(prefix string) bool {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if sentAt, ok := s.recent[prefix]; ok && now.Sub(sentAt) < rejectionTTL {
		return false
	}
	if len(s.recent) >= rejectionCacheMax {
		var oldest string
		var oldestAt time.Time
		for p, at := range s.recent {
			if now.Sub(at) >= rejectionTTL {
				delete(s.recent, p)
			} else if oldest == "" || at.Before(oldestAt) {
				oldest, oldestAt = p, at
			}
		}
		// Still full: drop the oldest entry so memory stays bounded.
		if len(s.recent) >= rejectionCacheMax && oldest != "" {
			delete(s.recent, oldest)
		}
	}
	s.recent[prefix] = now
	return true
}

// Touch sets last_used_at of the key, at most once per minute, but at once after a rejection (so a recovered key
// clears its "Rejected" chip). Callers treat a failure as best effort.
func (s *Service) Touch(ctx context.Context, key Key) error {
	return db.WithTenant(ctx, s.pool, key.TenantID, db.Options{ProjectID: key.ProjectID}, func(ctx context.Context, tx db.TenantTx) error {
		return touch(ctx, tx, key.KeyID)
	})
}

// Whoami is the project name, environment name and kind, and the time of the newest event of the key's environment.
func (s *Service) Whoami(ctx context.Context, key Key) (Whoami, error) {
	var out Whoami
	err := db.WithTenant(ctx, s.pool, key.TenantID, db.Options{ProjectID: key.ProjectID}, func(ctx context.Context, tx db.TenantTx) error {
		project, environment, slug, last, err := readKeyTarget(ctx, tx, key)
		if err != nil {
			return err
		}
		out = Whoami{Project: project, Environment: environment, Kind: EnvironmentKind(slug), LastEventAt: last}
		return nil
	})
	return out, err
}
