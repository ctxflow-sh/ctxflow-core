package analytics

import (
	"fmt"
	"strconv"
	"time"
)

// The buckets of a series read: a statement writes the start of one in epoch seconds.

// bucketSeconds is the size of the buckets as the statements take it; 0 reads per UTC day.
func bucketSeconds(period time.Duration) int64 { return int64(period / time.Second) }

// bucketStart is the start of a bucket as the statements write it.
func bucketStart(label string) (int64, error) {
	at, err := strconv.ParseInt(label, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("bucket %q: %w", label, err)
	}
	return at, nil
}

// bucketOf is the start of the bucket a time is in.
func bucketOf(at time.Time, period time.Duration) int64 {
	seconds := bucketSeconds(period)
	return at.Unix() / seconds * seconds
}
