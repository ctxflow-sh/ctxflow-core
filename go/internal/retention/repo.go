package retention

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// project is a project and the days its text is kept.
type project struct {
	id   string
	days int32
}

// cut is an environment with a ledger retention and the highest seq of its ledger to delete.
type cut struct {
	projectID     string
	environmentID string
	upTo          int64
}

func readTenantIDs(ctx context.Context, tx db.Unscoped) ([]string, error) {
	ids, err := New(db.Q(tx)).ListTenantIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("list tenants: %w", err)
	}
	return ids, nil
}

// readDueProjects lists the projects of the tenant with text past their retention, one probe each.
func readDueProjects(ctx context.Context, tx db.TenantTx, tenantID string) ([]project, error) {
	q := New(db.Q(tx))
	rows, err := q.ListTextRetentions(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list text retentions: %w", err)
	}
	var out []project
	for _, r := range rows {
		if err := tx.InProject(ctx, r.ID); err != nil {
			return nil, err
		}
		due, err := q.HasDueText(ctx, HasDueTextParams{TenantID: tenantID, ProjectID: r.ID, Days: r.TextRetentionDays})
		if err != nil {
			return nil, fmt.Errorf("probe due text: %w", err)
		}
		if due {
			out = append(out, project{id: r.ID, days: r.TextRetentionDays})
		}
	}
	return out, nil
}

// expireBatch expires one batch of the project's text past its retention; the transaction is in the project.
func expireBatch(ctx context.Context, tx db.TenantTx, tenantID string, p project, limit int32) (int64, error) {
	n, err := New(db.Q(tx)).ExpireText(ctx, ExpireTextParams{TenantID: tenantID, ProjectID: p.id, Days: p.days, Batch: limit})
	if err != nil {
		return 0, fmt.Errorf("expire text: %w", err)
	}
	return n, nil
}

// readDueCuts lists the environments of the tenant whose ledger has events to delete, with the cut of each.
func readDueCuts(ctx context.Context, tx db.TenantTx, tenantID string) ([]cut, error) {
	q := New(db.Q(tx))
	envs, err := q.ListLedgerRetentions(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list ledger retentions: %w", err)
	}
	var out []cut
	for _, e := range envs {
		if e.LedgerRetentionDays == nil {
			continue
		}
		if err := tx.InProject(ctx, e.ProjectID); err != nil {
			return nil, err
		}
		row, err := q.LedgerCut(ctx, LedgerCutParams{
			TenantID: tenantID, ProjectID: e.ProjectID, EnvironmentID: e.ID, Days: *e.LedgerRetentionDays,
		})
		if err != nil {
			return nil, fmt.Errorf("find the ledger cut: %w", err)
		}
		if row.Due {
			out = append(out, cut{projectID: e.ProjectID, environmentID: e.ID, upTo: row.CutSeq})
		}
	}
	return out, nil
}

// seqTable is a table whose rows go with the ledger events they came from, in the order they are deleted.
type seqTable int

const (
	tableSpanText seqTable = iota
	tableSpan
)

// deleteSeqBatch deletes one batch of the rows of t with seq at or below the cut; the transaction is in the project.
func deleteSeqBatch(ctx context.Context, tx db.TenantTx, tenantID string, c cut, t seqTable, limit int32) (int64, error) {
	q := New(db.Q(tx))
	if t == tableSpanText {
		n, err := q.DeleteSpanTextBatch(ctx, DeleteSpanTextBatchParams{
			TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID, UpTo: c.upTo, Batch: limit,
		})
		if err != nil {
			return 0, fmt.Errorf("delete span text: %w", err)
		}
		return n, nil
	}
	n, err := q.DeleteSpanBatch(ctx, DeleteSpanBatchParams{
		TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID, UpTo: c.upTo, Batch: limit,
	})
	if err != nil {
		return 0, fmt.Errorf("delete spans: %w", err)
	}
	return n, nil
}

// trimBatch deletes one batch of the ledger events of the cut, and the end-user lookup rows of the traces the cut
// removed, in the same transaction. It returns the events deleted.
func trimBatch(ctx context.Context, tx db.TenantTx, tenantID string, c cut, limit int32) (int32, error) {
	q := New(db.Q(tx))
	n, err := q.TrimLedger(ctx, TrimLedgerParams{
		TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID, UpTo: c.upTo, Batch: limit,
	})
	if err != nil {
		return 0, fmt.Errorf("trim ledger: %w", err)
	}
	if err := q.TrimEndUserTraces(ctx, TrimEndUserTracesParams{TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID}); err != nil {
		return 0, fmt.Errorf("trim end-user traces: %w", err)
	}
	return n, nil
}
