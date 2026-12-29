package evals

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// judgeQueries are the queries of the evaluators and their runs on a transaction.
func judgeQueries(tx db.TenantTx) *Queries { return New(db.Q(tx)) }

// storesText is the "Store text" setting of the project.
func storesText(ctx context.Context, tx db.TenantTx, tenantID, projectID string) (bool, error) {
	on, err := judgeQueries(tx).LockTextRules(ctx, LockTextRulesParams{TenantID: tenantID, ID: projectID})
	if errors.Is(err, db.ErrNoRows) {
		return false, apierr.NewNotFound(projectNotFoundMessage)
	}
	return on, db.Wrap(err, "text setting")
}

// evaluators returns the evaluators of a project, or the one with id.
func evaluators(ctx context.Context, tx db.TenantTx, tenantID, projectID string, id *string) ([]ListEvaluatorsRow, error) {
	rows, err := judgeQueries(tx).ListEvaluators(ctx, ListEvaluatorsParams{TenantID: tenantID, ProjectID: projectID, ID: id})
	return rows, db.Wrap(err, "list evaluators")
}

// evaluator returns one evaluator with its field and prompt, or a NOT_FOUND domain error.
func evaluator(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) (ListEvaluatorsRow, error) {
	rows, err := evaluators(ctx, tx, tenantID, projectID, &id)
	if err != nil {
		return ListEvaluatorsRow{}, err
	}
	if len(rows) == 0 {
		return ListEvaluatorsRow{}, apierr.NewNotFound(evaluatorNotFoundMessage)
	}
	return rows[0], nil
}

// lockEvaluatorRow locks one evaluator until the transaction ends.
func lockEvaluatorRow(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) (Evaluator, error) {
	row, err := judgeQueries(tx).LockEvaluator(ctx, LockEvaluatorParams{TenantID: tenantID, ProjectID: projectID, ID: id})
	if errors.Is(err, db.ErrNoRows) {
		return Evaluator{}, apierr.NewNotFound(evaluatorNotFoundMessage)
	}
	return row, db.Wrap(err, "lock evaluator")
}

// addEvaluator inserts an evaluator; a name the project has is a CONFLICT.
func addEvaluator(ctx context.Context, tx db.TenantTx, p InsertEvaluatorParams) (Evaluator, error) {
	row, err := judgeQueries(tx).InsertEvaluator(ctx, p)
	if constraint, ok := db.UniqueViolation(err); ok && constraint == "evaluator_name_uq" {
		return Evaluator{}, apierr.NewConflict(evaluatorNameTakenMessage)
	}
	if err != nil {
		return Evaluator{}, fmt.Errorf("insert evaluator: %w", err)
	}
	return row, nil
}

// builtInVersion is the version that holds this built-in text, or ok false.
func builtInVersion(ctx context.Context, tx db.TenantTx, p FindBuiltInVersionParams) (EvaluatorVersion, bool, error) {
	row, err := judgeQueries(tx).FindBuiltInVersion(ctx, p)
	if errors.Is(err, db.ErrNoRows) {
		return EvaluatorVersion{}, false, nil
	}
	return row, err == nil, db.Wrap(err, "built-in version")
}

// runRows returns a page of the runs of an environment, or one run.
func runRows(ctx context.Context, tx db.TenantTx, p ListRunsParams) ([]ListRunsRow, error) {
	rows, err := judgeQueries(tx).ListRuns(ctx, p)
	return rows, db.Wrap(err, "list runs")
}

// oldestRun is the oldest unfinished run of the environment, or ok false.
func oldestRun(ctx context.Context, tx db.TenantTx, env db.Environment) (NextRunRow, bool, error) {
	row, err := judgeQueries(tx).NextRun(ctx, NextRunParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
	})
	if errors.Is(err, db.ErrNoRows) {
		return NextRunRow{}, false, nil
	}
	return row, err == nil, db.Wrap(err, "next run")
}

// lockQueue serializes, until the transaction ends, a launch in an environment and the end of the execution that works
// its runs: a run is never committed while that execution is closing without it.
func lockQueue(ctx context.Context, tx db.TenantTx, environmentID string) error {
	return db.Wrap(judgeQueries(tx).LockKeys(ctx, []string{"judge:" + environmentID}), "lock runs")
}

func addBuiltInEvaluator(ctx context.Context, tx db.TenantTx, p InsertBuiltInEvaluatorParams) error {
	return db.Wrap(judgeQueries(tx).InsertBuiltInEvaluator(ctx, p), "built-in evaluator")
}

// addVersion stores a text as the next version of an evaluator.
func addVersion(ctx context.Context, tx db.TenantTx, e Evaluator, instructions string, createdBy *string) (EvaluatorVersion, error) {
	v, err := judgeQueries(tx).InsertVersion(ctx, InsertVersionParams{
		ID: uuid.NewString(), TenantID: e.TenantID, ProjectID: e.ProjectID, EvaluatorID: e.ID, Instructions: instructions,
		CreatedBy: createdBy,
	})
	return v, db.Wrap(err, "insert version")
}

// useVersion makes a version the one in use; nil is the built-in prompt.
func useVersion(ctx context.Context, tx db.TenantTx, e Evaluator, versionID *string) error {
	return db.Wrap(judgeQueries(tx).SetEvaluatorVersion(ctx, SetEvaluatorVersionParams{
		TenantID: e.TenantID, ProjectID: e.ProjectID, ID: e.ID, VersionID: versionID,
	}), "set version")
}

// requireConnection is NOT_FOUND when the project has no such model connection.
func requireConnection(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) error {
	exists, err := judgeQueries(tx).ConnectionExists(ctx, ConnectionExistsParams{TenantID: tenantID, ProjectID: projectID, ID: id})
	if err != nil {
		return db.Wrap(err, "find connection")
	}
	if !exists {
		return apierr.NewNotFound(connectionNotFoundMessage)
	}
	return nil
}

func setDefaultModel(ctx context.Context, tx db.TenantTx, e Evaluator, d DefaultModel) error {
	return db.Wrap(judgeQueries(tx).SetEvaluatorModel(ctx, SetEvaluatorModelParams{
		TenantID: e.TenantID, ProjectID: e.ProjectID, ID: e.ID, ConnectionID: d.ConnectionID, Model: d.Model,
	}), "set default model")
}

func versions(ctx context.Context, tx db.TenantTx, p ListVersionsParams) ([]EvaluatorVersion, error) {
	rows, err := judgeQueries(tx).ListVersions(ctx, p)
	return rows, db.Wrap(err, "list versions")
}

func unfinishedRuns(ctx context.Context, tx db.TenantTx, env db.Environment) (bool, error) {
	more, err := judgeQueries(tx).HasUnfinishedRun(ctx, HasUnfinishedRunParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
	})
	return more, db.Wrap(err, "unfinished runs")
}

func closeRunIfDone(ctx context.Context, tx db.TenantTx, runID string, stopped bool) error {
	return db.Wrap(judgeQueries(tx).FinishRunIfDone(ctx, FinishRunIfDoneParams{ID: runID, Stopped: stopped}), "finish run")
}

func insertTurns(ctx context.Context, tx db.TenantTx, p InsertRunItemsParams) error {
	return db.Wrap(judgeQueries(tx).InsertRunItems(ctx, p), "insert turns")
}

// isRunOpen reports whether a run of the environment has not ended.
func isRunOpen(ctx context.Context, tx db.TenantTx, env db.Environment, runID string) (bool, error) {
	open, err := judgeQueries(tx).RunOpen(ctx, RunOpenParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ID: runID,
	})
	return open, db.Wrap(err, "read run")
}

// countTurns counts the traces of the window of a filter, up to maxScannedSpans activity spans.
func countTurns(ctx context.Context, tx db.TenantTx, env db.Environment, f RunFilter) (CountTurnTracesRow, error) {
	row, err := judgeQueries(tx).CountTurnTraces(ctx, CountTurnTracesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		FromAt: &f.From, ToAt: &f.To, Floor: env.ReceivedFrom(), SpanCap: maxScannedSpans + 1,
	})
	return row, db.Wrap(err, "count turns")
}

// failUnansweredRun gives the timeouts of a run that ends with no turn answered the reason that fails it.
func failUnansweredRun(ctx context.Context, tx db.TenantTx, runID string) error {
	return db.Wrap(judgeQueries(tx).FailUnanswered(ctx, runID), "fail unanswered run")
}

// holdConnection is requireConnection for a row that will point at the connection: it cannot be deleted until the
// transaction ends.
func holdConnection(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) error {
	_, err := judgeQueries(tx).ShareConnectionURL(ctx, ShareConnectionURLParams{TenantID: tenantID, ProjectID: projectID, ID: id})
	if errors.Is(err, db.ErrNoRows) {
		return apierr.NewNotFound(connectionNotFoundMessage)
	}
	return db.Wrap(err, "hold connection")
}

// lockedBaseURL is the address of a connection, which cannot change until the transaction ends.
func lockedBaseURL(ctx context.Context, tx db.TenantTx, env db.Environment, connectionID string) (string, error) {
	url, err := judgeQueries(tx).ShareConnectionURL(ctx, ShareConnectionURLParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, ID: connectionID,
	})
	return url, db.Wrap(err, "read connection address")
}
