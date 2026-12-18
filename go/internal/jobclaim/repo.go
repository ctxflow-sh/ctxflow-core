package jobclaim

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jobs"
)

// claimJobs claims the jobs of due whose last start is older than their interval and returns their names.
func claimJobs(ctx context.Context, tx db.Unscoped, due []jobs.Job) ([]string, error) {
	names := make([]string, len(due))
	seconds := make([]float64, len(due))
	for i, d := range due {
		names[i], seconds[i] = d.Name, d.Interval.Seconds()
	}
	claimed, err := New(db.Q(tx)).ClaimDue(ctx, ClaimDueParams{Names: names, IntervalSeconds: seconds})
	if err != nil {
		return nil, fmt.Errorf("claim due jobs: %w", err)
	}
	return claimed, nil
}

// listJobNames returns the names of the jobs that have a row in job_run.
func listJobNames(ctx context.Context, tx db.Unscoped) ([]string, error) {
	names, err := New(db.Q(tx)).ListNames(ctx)
	if err != nil {
		return nil, fmt.Errorf("list job rows: %w", err)
	}
	return names, nil
}
