package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jsonx"
)

// The reads of the provenance graph: one bounded read per level of the walk, narrowed by the artifacts of the frontier
// (span_artifact_ref_artifact_idx), then by the spans those reads found.

type hopSpan struct{ TraceID, SpanID string }

// pairsJSON is the distinct (kind, ref) of the versions, as the rows the queries join.
func pairsJSON(versions []versionRef) ([]byte, error) {
	type pair struct {
		K string `json:"k"`
		F string `json:"f"`
	}
	seen := map[string]bool{}
	pairs := []pair{}
	for _, v := range versions {
		if !seen[v.artifactKey()] {
			seen[v.artifactKey()] = true
			pairs = append(pairs, pair{v.Kind, v.Ref})
		}
	}
	return json.Marshal(pairs)
}

// loadHopSpans are the spans that name any of the artifacts on one of the sides, narrowed to the runs when given.
func loadHopSpans(ctx context.Context, tx db.TenantTx, env db.Environment, wanted []versionRef, directions, runs []string, limit int) ([]hopSpan, error) {
	pairs, err := pairsJSON(wanted)
	if err != nil {
		return nil, fmt.Errorf("hop pairs: %w", err)
	}
	rows, err := New(db.Q(tx)).ProvenanceHopSpans(ctx, ProvenanceHopSpansParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ReceivedFloor: env.ReceivedFrom(),
		Pairs: pairs, Directions: directions, HasRuns: runs != nil, Runs: runs, RowLimit: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("hop spans: %w", err)
	}
	out := make([]hopSpan, len(rows))
	for i, r := range rows {
		out[i] = hopSpan(r)
	}
	return out, nil
}

func loadIsNamed(ctx context.Context, tx db.TenantTx, env db.Environment, kind, ref string) (bool, error) {
	named, err := New(db.Q(tx)).ProvenanceIsNamed(ctx, ProvenanceIsNamedParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Kind: kind, Ref: ref, ReceivedFloor: env.ReceivedFrom(),
	})
	if err != nil {
		return false, fmt.Errorf("artifact named: %w", err)
	}
	return named, nil
}

// callRow is a tool call: its row id and when it started.
type callRow struct {
	ID          int64   `json:"id"`
	StartedText *string `json:"started_text"`
	StartedISO  *string `json:"started_iso"`
}

// loadCall is the latest version of a span of a trace by its span ref; nil when there is none.
func loadCall(ctx context.Context, tx db.TenantTx, env db.Environment, traceID, spanRef string) (*callRow, error) {
	bodies, err := New(db.Q(tx)).ProvenanceCall(ctx, ProvenanceCallParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceID: traceID, SpanRef: spanRef, ReceivedFloor: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("provenance call: %w", err)
	}
	rows, err := jsonx.DecodeAll[callRow](bodies, "provenance call")
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// itemRow is a retrieved item.
type itemRow struct {
	Kind        string  `json:"kind"`
	ItemRef     string  `json:"item_ref"`
	ContentHash *string `json:"content_hash"`
	TextHash    *string `json:"text_hash"`
	Version     *string `json:"version"`
}

// loadItem is the item a call retrieved at a rank; nil when there is none.
func loadItem(ctx context.Context, tx db.TenantTx, env db.Environment, spanID int64, rank int) (*itemRow, error) {
	bodies, err := New(db.Q(tx)).ProvenanceItem(ctx, ProvenanceItemParams{ReceivedFloor: env.ReceivedFrom(),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, SpanID: spanID, Rank: int64(rank),
	})
	if err != nil {
		return nil, fmt.Errorf("provenance item: %w", err)
	}
	rows, err := jsonx.DecodeAll[itemRow](bodies, "provenance item")
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// loadArtifactVersions are the version keys the steps name for an artifact, newest write first.
func loadArtifactVersions(ctx context.Context, tx db.TenantTx, env db.Environment, kind, ref string) ([]string, error) {
	rows, err := New(db.Q(tx)).ProvenanceArtifactVersions(ctx, ProvenanceArtifactVersionsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Kind: kind, Ref: ref, ReceivedFloor: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("artifact versions: %w", err)
	}
	keys := make([]string, len(rows))
	for i, r := range rows {
		keys[i] = versionKeyOf(r.VersionLabel, r.VersionHash)
	}
	return keys, nil
}

type writeRow struct {
	Direction    string  `json:"direction"`
	Kind         string  `json:"kind"`
	Ref          string  `json:"ref"`
	VersionLabel *string `json:"version_label"`
	VersionHash  *string `json:"version_hash"`
	StepKind     string  `json:"step_kind"`
	Micros       string  `json:"micros"`
	ISO          string  `json:"iso"`
	Seq          int     `json:"seq"`
	SpanRef      string  `json:"span_ref"`
	Service      *string `json:"service"`
}

func (r writeRow) event() (writeEvent, error) {
	at, err := strconv.ParseInt(r.Micros, 10, 64)
	if err != nil {
		return writeEvent{}, fmt.Errorf("write time %q: %w", r.Micros, err)
	}
	return writeEvent{IsDelete: r.Direction == "input", At: at, ISO: r.ISO, Seq: r.Seq, VersionKey: versionKeyOf(r.VersionLabel, r.VersionHash),
		StepSpanRef: r.SpanRef, StepKind: r.StepKind, Service: textOr(r.Service, "")}, nil
}

// loadWrites are the writes and deletes of the artifacts, by `kind\0ref`.
func loadWrites(ctx context.Context, tx db.TenantTx, env db.Environment, artifacts []versionRef) (map[string][]writeEvent, error) {
	out := map[string][]writeEvent{}
	if len(artifacts) == 0 {
		return out, nil
	}
	pairs, err := pairsJSON(artifacts)
	if err != nil {
		return nil, fmt.Errorf("write pairs: %w", err)
	}
	bodies, err := New(db.Q(tx)).ProvenanceWrites(ctx, ProvenanceWritesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Pairs: pairs, ReceivedFloor: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("provenance writes: %w", err)
	}
	rows, err := jsonx.DecodeAll[writeRow](bodies, "provenance writes")
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		ev, err := r.event()
		if err != nil {
			return nil, err
		}
		key := r.Kind + keySep + r.Ref
		out[key] = append(out[key], ev)
	}
	return out, nil
}

// consumerRow is a retrieved item that names an artifact of the graph, with its span.
type consumerRow struct {
	TraceID     string  `json:"trace_id"`
	SpanID      string  `json:"span_id"`
	ItemRef     string  `json:"item_ref"`
	Kind        string  `json:"kind"`
	ContentHash *string `json:"content_hash"`
	TextHash    *string `json:"text_hash"`
}

// loadConsumers are the retrieved items that name one of the item ids, at most limit rows.
func loadConsumers(ctx context.Context, tx db.TenantTx, env db.Environment, itemRefs []string, limit int) ([]consumerRow, error) {
	bodies, err := New(db.Q(tx)).ProvenanceConsumers(ctx, ProvenanceConsumersParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ReceivedFloor: env.ReceivedFrom(),
		ItemRefs: itemRefs, RowLimit: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("provenance consumers: %w", err)
	}
	return jsonx.DecodeAll[consumerRow](bodies, "provenance consumers")
}
