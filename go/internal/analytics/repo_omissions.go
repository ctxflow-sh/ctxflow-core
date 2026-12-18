package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The reads of the omissions and the tool stats. Every read starts from a narrowed set: the activity spans of the window,
// raised to the retention floor, then the turns and calls built over them.

// epochText is a timestamp text that stands for "unused" in a parameter: the statement ignores it.
const epochText = "1970-01-01 00:00:00+00"

// omissionSlice is the dated slice of the list, or the turns with no start time.
type omissionSlice struct {
	Dated  bool
	Lo, Hi string
}

func (s omissionSlice) bounds() (lo, hi string) {
	if !s.Dated {
		return epochText, epochText
	}
	return s.Lo, s.Hi
}

// omissionKeyset is the position a read of candidates continues from. At nil is the undated stage.
type omissionKeyset struct {
	At     *string
	Trace  string
	Turn   string
	Strict bool
}

// omissionCandidate is a turn of a candidate read: its trace, its turn span (nil for the synthesized turn of a trace) and
// its start time as the database prints it (nil with none).
type omissionCandidate struct {
	TraceID  string
	TurnSpan *string
	At       *string
}

// wantedKinds is which candidates a read keeps: those that may hold an omission of the kinds the call computes.
type wantedKinds struct {
	NoRetrieval, Failed, Stale bool
}

// omissionWindow is the window of a read: from raised to the retention floor, and to.
type omissionWindow struct {
	From, To time.Time
	Agent    *string
}

// loadOmissionCounts is the high-confidence omissions per kind (not stale_context) over the turns of the window.
func loadOmissionCounts(ctx context.Context, tx db.TenantTx, env db.Environment, w omissionWindow) (map[string]int, error) {
	rows, err := New(db.Q(tx)).OmissionSliceCounts(ctx, OmissionSliceCountsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		FromAt: w.From, ToAt: w.To, Agent: w.Agent, Floor: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("omission counts: %w", err)
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.Kind] = int(r.N)
	}
	return out, nil
}

// loadOmissionCandidates is one batch of candidate turns of a slice of the traces, newest first.
func loadOmissionCandidates(ctx context.Context, tx db.TenantTx, env db.Environment, w omissionWindow, traces []string, slice omissionSlice, want wantedKinds, k *omissionKeyset) ([]omissionCandidate, error) {
	lo, hi := slice.bounds()
	// The traces go as one JSON array read through a subquery: the planner then sizes the list as a set to join, not as
	// a constant, and walks the spans by identity (as the TS reader does) instead of sorting the whole window.
	list, err := json.Marshal(traces)
	if err != nil {
		return nil, fmt.Errorf("encode traces: %w", err)
	}
	p := OmissionCandidatesParams{
		WantNoRetrieval: want.NoRetrieval, WantFailed: want.Failed, WantStale: want.Stale, Agent: w.Agent,
		Dated: slice.Dated, SliceLo: lo, SliceHi: hi, KsAt: epochText,
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: w.From, ToAt: w.To,
		Traces: list, Floor: env.ReceivedFrom(),
	}
	if k != nil {
		p.KsTrace, p.KsTurn, p.KsStrict = k.Trace, k.Turn, k.Strict
		p.KsDated, p.KsUndated = k.At != nil, k.At == nil
		if k.At != nil {
			p.KsAt = *k.At
		}
	}
	rows, err := New(db.Q(tx)).OmissionCandidates(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("omission candidates: %w", err)
	}
	out := make([]omissionCandidate, len(rows))
	for i, r := range rows {
		out[i] = omissionCandidate{TraceID: r.TraceID}
		if r.HasTurnSpan {
			out[i].TurnSpan = &rows[i].TurnSpan
		}
		if r.HasStart {
			out[i].At = &rows[i].At
		}
	}
	return out, nil
}

// loadOmissionTraces is the traces that have an activity span in the slice, inside the window.
func loadOmissionTraces(ctx context.Context, tx db.TenantTx, env db.Environment, w omissionWindow, slice omissionSlice) ([]string, error) {
	lo, hi := slice.bounds()
	ids, err := New(db.Q(tx)).OmissionSliceTraces(ctx, OmissionSliceTracesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: w.From, ToAt: w.To,
		Dated: slice.Dated, SliceLo: lo, SliceHi: hi,
	})
	if err != nil {
		return nil, fmt.Errorf("omission traces: %w", err)
	}
	return ids, nil
}

// startBounds is the first and last start time (as text) of the activity spans of the window; ok is false with none.
func loadStartBounds(ctx context.Context, tx db.TenantTx, env db.Environment, w omissionWindow) (lo, hi string, ok bool, err error) {
	r, err := New(db.Q(tx)).OmissionStartBounds(ctx, OmissionStartBoundsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: w.From, ToAt: w.To,
	})
	if err != nil {
		return "", "", false, fmt.Errorf("omission bounds: %w", err)
	}
	return r.Lo, r.Hi, r.HasStart, nil
}

// loadSliceEnd is the end of the first slice: a microsecond after the time.
func loadSliceEnd(ctx context.Context, tx db.TenantTx, at string) (string, error) {
	hi, err := New(db.Q(tx)).OmissionSliceEnd(ctx, at)
	if err != nil {
		return "", fmt.Errorf("slice end: %w", err)
	}
	return hi, nil
}

// loadSliceDone is whether the end of a slice is at or before the lower bound of the window.
func loadSliceDone(ctx context.Context, tx db.TenantTx, hi, lo string) (bool, error) {
	done, err := New(db.Q(tx)).OmissionSliceBelowFloor(ctx, OmissionSliceBelowFloorParams{Hi: hi, Lo: lo})
	if err != nil {
		return false, fmt.Errorf("slice done: %w", err)
	}
	return done, nil
}

// loadSliceStart is the start of a slice `width` seconds wide that ends at hi.
func loadSliceStart(ctx context.Context, tx db.TenantTx, hi string, width float64) (string, error) {
	lo, err := New(db.Q(tx)).OmissionSliceStart(ctx, OmissionSliceStartParams{Hi: hi, Width: width})
	if err != nil {
		return "", fmt.Errorf("slice start: %w", err)
	}
	return lo, nil
}

// loadSubjectHashes is the md5 of each subject: the order of the omissions inside a turn, and the cursor.
func loadSubjectHashes(ctx context.Context, tx db.TenantTx, subjects []string) (map[string]string, error) {
	out := make(map[string]string, len(subjects))
	if len(subjects) == 0 {
		return out, nil
	}
	rows, err := New(db.Q(tx)).OmissionSubjectHashes(ctx, subjects)
	if err != nil {
		return nil, fmt.Errorf("subject hashes: %w", err)
	}
	for _, r := range rows {
		out[r.Subject] = r.Hash
	}
	return out, nil
}

// loadToolStats is the tools of the window and the first destinations of each, with the offset in the tool list.
func loadToolStats(ctx context.Context, tx db.TenantTx, env db.Environment, w omissionWindow, offset int) ([]toolRow, []targetRow, error) {
	row, err := New(db.Q(tx)).ToolStats(ctx, ToolStatsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: w.From, ToAt: w.To,
		Agent: w.Agent, Floor: env.ReceivedFrom(), ToolOffset: wire.Int32(offset), MaxTools: maxTools, MaxTargets: maxTargetsPerTool,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("tool stats: %w", err)
	}
	var tools []toolRow
	if err := json.Unmarshal([]byte(row.Tools), &tools); err != nil {
		return nil, nil, fmt.Errorf("tool stats: %w", err)
	}
	var targets []targetRow
	if err := json.Unmarshal([]byte(row.Targets), &targets); err != nil {
		return nil, nil, fmt.Errorf("tool stats: %w", err)
	}
	return tools, targets, nil
}
