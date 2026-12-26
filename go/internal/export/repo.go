// Package export is the project export: the score fields of a project and the ledger rows, the text rows and the scores
// of every environment, as NDJSON or CSV, read page by page. The span tables are not exported; the ledger is the source
// of truth.
package export

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// scope is the project an export reads: every query is narrowed by it.
type scope struct{ tenantID, projectID string }

// loadProject is the project of the tenant; NOT_FOUND when there is none.
func loadProject(ctx context.Context, tx db.TenantTx, sc scope) (ProjectRef, error) {
	row, err := New(db.Q(tx)).FindProject(ctx, FindProjectParams{TenantID: sc.tenantID, ID: sc.projectID})
	if errors.Is(err, db.ErrNoRows) {
		return ProjectRef{}, apierr.NewNotFound("Project not found")
	}
	if err != nil {
		return ProjectRef{}, fmt.Errorf("find project: %w", err)
	}
	return ProjectRef(row), nil
}

// loadEnvironments is the live environments of the project, oldest first.
func loadEnvironments(ctx context.Context, tx db.TenantTx, sc scope) ([]EnvironmentRef, error) {
	rows, err := New(db.Q(tx)).ListEnvironments(ctx, ListEnvironmentsParams{TenantID: sc.tenantID, ProjectID: sc.projectID})
	if err != nil {
		return nil, fmt.Errorf("list environments: %w", err)
	}
	out := make([]EnvironmentRef, len(rows))
	for i, r := range rows {
		out[i] = EnvironmentRef(r)
	}
	return out, nil
}

// loadMaxSeq is the highest ledger seq of an environment, 0 when it has no events.
func loadMaxSeq(ctx context.Context, tx db.TenantTx, sc scope, environmentID string) (int64, error) {
	seq, err := New(db.Q(tx)).MaxSeq(ctx, MaxSeqParams{TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: environmentID})
	if err != nil {
		return 0, fmt.Errorf("read max seq: %w", err)
	}
	return seq, nil
}

// loadHidden is the traces of a pending end-user erasure among traceIDs, with the time of the request: the export
// must not show what the app hides.
func loadHidden(ctx context.Context, tx db.TenantTx, sc scope, environmentID string, traceIDs []string) (map[string]time.Time, error) {
	if len(traceIDs) == 0 {
		return nil, nil
	}
	rows, err := New(db.Q(tx)).HiddenTraces(ctx, HiddenTracesParams{
		TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: environmentID, TraceIds: traceIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("read hidden traces: %w", err)
	}
	out := make(map[string]time.Time, len(rows))
	for _, r := range rows {
		out[r.TraceID] = r.RequestedAt
	}
	return out, nil
}

// readEvents is the next page of ledger rows of an environment after seq `after`, up to `cut`, from the retention floor.
func readEvents(ctx context.Context, tx db.TenantTx, sc scope, environmentID string, after, cut int64, from time.Time) ([]EventsAfterRow, error) {
	rows, err := New(db.Q(tx)).EventsAfter(ctx, EventsAfterParams{
		TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: environmentID,
		After: after, Cut: cut, ReceivedFrom: from, RowLimit: PageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("read events: %w", err)
	}
	return rows, nil
}

// readTexts is the next stored values of an environment after row id `after`, up to `cut`, from the retention floor.
func readTexts(ctx context.Context, tx db.TenantTx, sc scope, environmentID string, after, cut int64, from time.Time) ([]TextAfterRow, error) {
	rows, err := New(db.Q(tx)).TextAfter(ctx, TextAfterParams{
		TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: environmentID,
		After: after, Cut: cut, ReceivedFrom: from, RowLimit: PageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("read texts: %w", err)
	}
	return rows, nil
}

// readValues are the values of these heads with the parts of the split ones, in the same order.
func readValues(ctx context.Context, tx db.TenantTx, sc scope, environmentID string, heads []TextAfterRow, from time.Time) ([]storedValue, error) {
	params := TextPartsParams{TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: environmentID, ReceivedFrom: from}
	for _, h := range heads {
		if h.Part != nil {
			params.TraceIds, params.SpanIds, params.Seqs = append(params.TraceIds, h.TraceID), append(params.SpanIds, h.SpanID), append(params.Seqs, h.Seq)
		}
	}
	var split map[int64]splitValue
	if len(params.Seqs) > 0 {
		parts, err := New(db.Q(tx)).TextParts(ctx, params)
		if err != nil {
			return nil, fmt.Errorf("read text parts: %w", err)
		}
		split = splitValues(parts)
	}
	out := make([]storedValue, len(heads))
	for i, h := range heads {
		out[i] = storedValue{head: h, split: split[h.ID]}
	}
	return out, nil
}

// readPieces is the bytes of each of these parts by row id; a part whose content is gone is not in it.
func readPieces(ctx context.Context, tx db.TenantTx, sc scope, environmentID string, ids []int64) (map[int64]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := New(db.Q(tx)).TextPieces(ctx, TextPiecesParams{
		TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: environmentID, Ids: ids,
	})
	if err != nil {
		return nil, fmt.Errorf("read text pieces: %w", err)
	}
	out := make(map[int64]string, len(rows))
	for _, r := range rows {
		if r.Found {
			out[r.ID] = r.Piece
		}
	}
	return out, nil
}
