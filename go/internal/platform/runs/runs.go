// Package runs is the standard library for background work of the core. A kind of work is registered once, at start-up,
// with the steps it takes; an execution of it keeps its state, phase, progress, result and history in the table
// job_execution. The executor is gue (the queue table gue_jobs): each step is one short transaction, and the next step
// is queued in the same transaction that stores the cursor of the one before. A step that waits on an external service
// is split in two such transactions with the wait between them (see External).
//
// One worker per process takes the steps of every kind, one after another. A step must therefore stay short, its
// external work included: a long one delays every other kind. Split big work into many steps.
//
// Nothing runs in the background by itself, but for a timer while external work is claimed, which brings the step back
// if its claim expires unsaved. Work is started by Start, by the process at start-up (Runner.Boot) and by
// request activity (Runner.Activity) when an execution is known to be due. A server that is idle makes no query: the
// container and the database can sleep. Any number of instances (also none) is safe: the queue row and the execution
// row of a step are locked for the transaction of the step. External work holds no lock: the execution and its queue
// row are claimed for the step timeout, and only the holder of the claim may save.
//
// An execution has a scope: the instance (no tenant: the sweeps) or an environment (with the tenant, project and
// environment: a verification). Steps of an environment run in the tenant of the execution, so row-level security applies.
package runs

import (
	"encoding/json"
	"fmt"
	"time"
)

// Level says whose an execution is.
type Level int

const (
	// Instance executions have no tenant. No tenant can see them.
	Instance Level = iota
	// Environment executions belong to one environment of an organization. Only that organization can see them.
	Environment
)

// Scope says to whom an execution belongs.
type Scope struct {
	TenantID      string `json:"tenantId,omitempty"`
	ProjectID     string `json:"projectId,omitempty"`
	EnvironmentID string `json:"environmentId,omitempty"`
}

// InstanceScope is the scope of an execution of the instance.
func InstanceScope() Scope { return Scope{} }

// EnvironmentScope is the scope of an execution of one environment.
func EnvironmentScope(tenantID, projectID, environmentID string) Scope {
	return Scope{TenantID: tenantID, ProjectID: projectID, EnvironmentID: environmentID}
}

// Level is Instance for the scope of the instance and Environment for any other.
func (s Scope) Level() Level {
	if s.TenantID == "" {
		return Instance
	}
	return Environment
}

// check reports a scope that is not whole: all three ids or none.
func (s Scope) check(want Level) error {
	whole := s.Level() == Instance && s.ProjectID == "" && s.EnvironmentID == "" ||
		s.TenantID != "" && s.ProjectID != "" && s.EnvironmentID != ""
	if !whole {
		return fmt.Errorf("runs: a scope has a tenant, a project and an environment, or none of them")
	}
	if s.Level() != want {
		return fmt.Errorf("runs: the kind works on another level than this scope")
	}
	return nil
}

// Status is the state of an execution. A running execution that has not shown life for a while is reported as Paused.
type Status string

// The statuses of an execution.
const (
	Queued    Status = "queued"
	Running   Status = "running"
	Succeeded Status = "succeeded"
	Failed    Status = "failed"
)

// Execution is one run of a kind, as the API and the monitoring read it.
type Execution struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Scope Scope  `json:"scope"`
	// Status is what the table says.
	Status Status `json:"status"`
	// Paused is derived at read time: the execution is running and its last heartbeat is older than the threshold, so no
	// process is working on it now (the next trigger resumes it).
	Paused bool `json:"paused"`
	// Phase is the code of the current phase, one of the phases the kind declares ("" for a kind with none).
	Phase string `json:"phase,omitempty"`
	// PhaseIndex counts from 1; PhaseCount is the number of phases of the kind.
	PhaseIndex int `json:"phaseIndex"`
	PhaseCount int `json:"phaseCount"`
	// Done and Total are the progress inside the current phase; Total is nil when it is not known.
	Done  int64  `json:"done"`
	Total *int64 `json:"total,omitempty"`
	// Note is optional data of the phase, as the kind wrote it.
	Note json.RawMessage `json:"note,omitempty"`
	// Input and Result are the typed documents of the kind (see Decode).
	Input  json.RawMessage `json:"input"`
	Result json.RawMessage `json:"result,omitempty"`
	// Attempts counts the failed attempts of the current step; Error is the last error (empty while the external work of
	// a retry runs).
	Attempts    int        `json:"attempts"`
	Error       string     `json:"error,omitempty"`
	RequestedBy string     `json:"requestedBy,omitempty"`
	RequestedAt time.Time  `json:"requestedAt"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	// HeartbeatAt is the last sign of life: the end of the last step, renewed while external work runs.
	HeartbeatAt *time.Time `json:"heartbeatAt,omitempty"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
}

// Decode reads a typed document (Input, Result, Note) of an execution.
func Decode[T any](raw json.RawMessage) (T, error) {
	var v T
	if len(raw) == 0 {
		return v, nil
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, fmt.Errorf("runs: decode document: %w", err)
	}
	return v, nil
}
