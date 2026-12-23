package projects

import (
	"ctxflow/internal/platform/jobs"
	"ctxflow/internal/platform/runs"
)

// Core code registers its own jobs.
func ungatedJobs(j *jobs.Runner, r *runs.Registry) {
	_ = j.Register("job")
	r.RegisterKind("kind")
}
