package analytics

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// The loaders of the series reads that no window read has.

// loadSilenceBuckets is the longest quiet time of each bucket of r that received a span. The window starts no earlier
// than the retention floor.
func loadSilenceBuckets(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, period time.Duration) (map[int64]time.Duration, error) {
	rows, err := db.Queried(ctx, "silence buckets", New(db.Q(tx)).SilenceBuckets, SilenceBucketsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		FromAt: env.RaiseToFloor(r.From), ToAt: r.To, BucketSeconds: bucketSeconds(period),
	})
	if err != nil {
		return nil, err
	}
	out := make(map[int64]time.Duration, len(rows))
	for _, row := range rows {
		at, err := bucketStart(row.Bucket)
		if err != nil {
			return nil, err
		}
		out[at] = time.Duration(row.QuietSeconds * float64(time.Second))
	}
	return out, nil
}

// loadRejectedKeyBuckets is the keys whose last rejection is in r, per bucket.
func loadRejectedKeyBuckets(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, period time.Duration) (map[int64]int, error) {
	rows, err := db.Queried(ctx, "count rejected keys per bucket", New(db.Q(tx)).RejectedKeyBuckets, RejectedKeyBucketsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		FromAt: r.From, ToAt: r.To, BucketSeconds: bucketSeconds(period),
	})
	if err != nil {
		return nil, err
	}
	out := make(map[int64]int, len(rows))
	for _, row := range rows {
		at, err := bucketStart(row.Bucket)
		if err != nil {
			return nil, err
		}
		out[at] = int(row.Keys)
	}
	return out, nil
}
