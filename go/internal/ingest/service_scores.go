package ingest

import (
	"context"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/evals"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// scoreFieldsCreatedBy is recorded on the score fields that ingestion creates.
const scoreFieldsCreatedBy = "ingest"

// Scorer writes scores (the evals module).
type Scorer interface {
	FieldLimits(ctx context.Context, tenantID string) (limits.Effective, error)
	WriteEach(ctx context.Context, tx db.TenantTx, env db.Environment, o evals.BatchOptions, entries []evals.Entry) ([]evals.Failed, error)
}

// scoreOptions is read before the transaction that writes, so that no transaction waits for the limits. With an error
// the options hold the default limits: the caller decides whether to go on with them.
func (s *Service) scoreOptions(ctx context.Context, c ledger.Context) (evals.BatchOptions, error) {
	effective, err := s.scorer.FieldLimits(ctx, c.TenantID)
	if err != nil {
		effective = limits.Defaults()
	}
	return evals.BatchOptions{UnknownFields: &effective, CreatedBy: scoreFieldsCreatedBy}, err
}

// scoreHook writes the scores of the evaluation events in the append transaction, so that a span and its scores are
// stored together. The write has a savepoint of its own: when the database refuses the data, the spans are stored all
// the same and failed receives the entries. Any other fault fails the whole append, for the sender to try again.
func (s *Service) scoreHook(c ledger.Context, o evals.BatchOptions, entries []evals.Entry, failed *[]evals.Failed) ledger.AppendHook {
	// The explanation of an evaluation is stored whole: the body limit of the request bounds it.
	o.WholeComments = true
	return func(ctx context.Context, tx db.TenantTx, _ []int64, _ ledger.AppendInfo) error {
		env := db.Environment{TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID}
		err := tx.Savepoint(ctx, func(ctx context.Context, tx db.TenantTx) (err error) {
			*failed, err = s.scorer.WriteEach(ctx, tx, env, o, entries)
			return err
		})
		if refusedData(err) {
			s.log.Error("ingest: scores of evaluation events not stored", "error", err)
			*failed = slices.Repeat([]evals.Failed{{Summary: "the score could not be written"}}, len(entries))
			return nil
		}
		return err
	}
}

// writeScores writes the scores of a request in the environment of its key and returns the entries refused, by their
// position in the body and in order. It does not touch the chain, so it does not wait for ingestion.
func (s *Service) writeScores(ctx context.Context, c ledger.Context, request scoreRequest) ([]scoreError, error) {
	refused := request.refused
	if len(request.entries) == 0 {
		return refused, nil
	}
	o, err := s.scoreOptions(ctx, c)
	if err != nil {
		return nil, err
	}
	var failed []evals.Failed
	err = db.WithEnvironment(ctx, s.pool, c.TenantID, c.ProjectID, c.EnvironmentID, db.EnvironmentOptions{},
		func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
			failed, err = s.scorer.WriteEach(ctx, tx, env, o, request.entries)
			return err
		})
	if err != nil {
		return nil, err
	}
	for _, f := range failed {
		refused = append(refused, scoreError{Index: request.at[f.Index], Reason: f.Reason})
	}
	slices.SortFunc(refused, func(a, b scoreError) int { return a.Index - b.Index })
	return refused, nil
}
