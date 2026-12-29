package evals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/llmconnections"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/llm"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/pagecursor"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/textx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The messages of the errors of the runs.
const (
	runNotFoundMessage        = "Run not found"
	turnNotFoundMessage       = "Turn not found"
	connectionNotFoundMessage = "Model connection not found"
	noStoredTextMessage       = "This project does not store text, so a judge cannot run"
	fieldTakenMessage         = "A field with the name of this evaluator exists with another value type"
	noTurnMessage             = "no turn matches the filter"
	promptChangedMessage      = "The prompt of the evaluator changed: review it and launch again"
	addressChangedMessage     = "The address of the model connection changed: review it and launch again"
)

const (
	// candidateBatch is the activity spans one query of the turns of a run reads.
	candidateBatch = 2000
	// maxScannedSpans is the most activity spans of a window that are read to find the turns of a run or to count them.
	maxScannedSpans = 50 * candidateBatch
	// sampleTurns is the turns an estimate reads the text of.
	sampleTurns = 200
	// materialBatch is the turns whose text is held at once.
	materialBatch = 20
	// markLength is the length of the random id of the marks around the data in a prompt.
	markLength = 12
)

// TurnReader reads what of a turn a judge may read, in the transaction of the caller. A key with no turn is absent from
// the result.
type TurnReader interface {
	ReadTurns(ctx context.Context, tx db.TenantTx, env db.Environment, keys []TurnKey) (map[TurnKey]TurnMaterial, error)
}

// Models opens the model connections of a project.
type Models interface {
	Open(ctx context.Context, c tenant.Context, projectID, id string) (*llm.Client, llmconnections.Connection, error)
}

// Judge holds the use cases of the evaluator runs, and works them in the background.
type Judge struct {
	svc    *Service
	turns  TurnReader
	models Models
	log    *slog.Logger
	kind   *runs.Registered[struct{}, judgeCursor, struct{}]
	now    func() time.Time
	// fromCommand is set by FromCommand.
	fromCommand bool
}

// FromCommand makes the runs suit a command that works what is due and ends: each command takes one step of a run, not
// the whole run, and leaves the turns as they are when it cannot open the key of the connection.
func (j *Judge) FromCommand() { j.fromCommand = true }

// commandStepGap is how long after a step taken by a command the next one is due: longer than a command works.
const commandStepGap = time.Minute

// NewJudge returns a Judge and registers its background kind on runner.
func NewJudge(s *Service, turns TurnReader, models Models, runner *runs.Runner, logger *slog.Logger) (*Judge, error) {
	j := &Judge{svc: s, turns: turns, models: models, log: logger, now: time.Now}
	kind, err := runs.Register(runner, j.kindDef())
	if err != nil {
		return nil, err
	}
	j.kind = kind
	return j, nil
}

// Run is a run of an evaluator over turns of an environment.
type Run struct {
	ID, EvaluatorID, EvaluatorName string
	Version                        PromptVersion
	// ConnectionID and ConnectionName are nil once the connection was deleted.
	ConnectionID, ConnectionName *string
	Model                        string
	Filter                       RunFilter
	RequestedBy                  *string
	CreatedAt                    time.Time
	FinishedAt                   *time.Time
	Status, StopReason           string
	Counts                       RunCounts
}

// environment runs fn in a transaction on an environment of the caller, and returns its scope.
func (j *Judge) environment(ctx context.Context, c tenant.Context, projectID, environmentID string, snapshot bool,
	fn func(context.Context, db.TenantTx, db.Environment) error,
) (runs.Scope, error) {
	var scope runs.Scope
	err := j.svc.inEnvironment(ctx, c, projectID, environmentID, snapshot, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		scope = runs.EnvironmentScope(env.TenantID, env.ProjectID, env.EnvironmentID)
		return fn(ctx, tx, env)
	})
	return scope, err
}

// withEvaluator runs fn with one evaluator, in a read of an environment of the caller.
func (j *Judge) withEvaluator(ctx context.Context, c tenant.Context, projectID, environmentID, evaluatorID string,
	fn func(context.Context, db.TenantTx, db.Environment, EvaluatorView) error,
) error {
	_, err := j.environment(ctx, c, projectID, environmentID, true, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		v, err := readEvaluator(ctx, tx, env.TenantID, env.ProjectID, evaluatorID)
		if err != nil {
			return err
		}
		return fn(ctx, tx, env, v)
	})
	return err
}

// limitOf is the number of turns a request may take: asked, or the most there is when it asks for none.
func limitOf(effective limits.Effective, asked int) (int, error) {
	ceiling, ok := effective[string(limits.EvalRunTurnsMax)]
	if !ok {
		ceiling = candidateBatch
	}
	if asked <= 0 {
		return int(ceiling), nil
	}
	return asked, effective.CheckCeiling(limits.EvalRunTurnsMax, float64(asked))
}

// prepare validates the filter of a request and fills its window and limit.
func (j *Judge) prepare(ctx context.Context, tenantID string, filter RunFilter) (RunFilter, limits.Effective, error) {
	effective, err := j.svc.FieldLimits(ctx, tenantID)
	if err != nil {
		return filter, nil, err
	}
	filter, err = filter.normalized(j.now())
	if err != nil {
		return filter, nil, err
	}
	filter.Limit, err = limitOf(effective, filter.Limit)
	return filter, effective, err
}

// selectTraces returns the newest traces of the filter, at most its limit. It reads the activity spans of the window
// newest first and stops as soon as it has enough, or after maxScannedSpans.
func selectTraces(ctx context.Context, tx db.TenantTx, env db.Environment, f RunFilter, unscoredField string) ([]string, error) {
	p := TurnCandidatesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		FromAt: &f.From, ToAt: &f.To, Floor: env.ReceivedFrom(), BeforeAt: f.To, BeforeID: 0, Batch: candidateBatch,
	}
	var out []string
	seen := map[string]bool{}
	for scanned := 0; scanned < maxScannedSpans; scanned += candidateBatch {
		rows, err := judgeQueries(tx).TurnCandidates(ctx, p)
		if err != nil {
			return nil, fmt.Errorf("turn candidates: %w", err)
		}
		kept, err := keptTraces(ctx, tx, env, f.Agent, unscoredField, unseen(rows, seen))
		if err != nil {
			return nil, err
		}
		out = append(out, kept...)
		if len(out) >= f.Limit {
			return out[:f.Limit], nil
		}
		if len(rows) < candidateBatch || rows[len(rows)-1].StartedAt == nil {
			return out, nil
		}
		p.BeforeAt, p.BeforeID = *rows[len(rows)-1].StartedAt, rows[len(rows)-1].ID
	}
	return out, nil
}

// unseen is the traces of the rows that no batch before held, in their order.
func unseen(rows []TurnCandidatesRow, seen map[string]bool) []string {
	var out []string
	for _, r := range rows {
		if !seen[r.TraceID] {
			seen[r.TraceID] = true
			out = append(out, r.TraceID)
		}
	}
	return out
}

// keptTraces is the traces that pass the agent and unscored filters, in their order.
func keptTraces(ctx context.Context, tx db.TenantTx, env db.Environment, agent, unscoredField string, traces []string) ([]string, error) {
	if agent == "" && unscoredField == "" || len(traces) == 0 {
		return traces, nil
	}
	p := FilterTurnTracesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Floor: env.ReceivedFrom(),
		TraceIds: traces,
	}
	if agent != "" {
		p.Agent = &agent
	}
	if unscoredField != "" {
		p.UnscoredField = &unscoredField
	}
	passed, err := judgeQueries(tx).FilterTurnTraces(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("filter turns: %w", err)
	}
	in := make(map[string]bool, len(passed))
	for _, id := range passed {
		in[id] = true
	}
	return slices.DeleteFunc(traces, func(id string) bool { return !in[id] }), nil
}

// usable is a VALIDATION error when the field of the evaluator cannot take a judge score any more.
func usable(v EvaluatorView) error {
	if !v.FieldArchived && v.FieldType != TypeText {
		return nil
	}
	return apierr.NewInvalid("the field "+v.FieldName+" is archived", "evaluatorId")
}

// unscoredOf is the field whose scored turns the filter leaves out, or "". A built-in evaluator with no field yet takes
// the one of its name, when the project already has it.
func unscoredOf(ctx context.Context, tx db.TenantTx, env db.Environment, f RunFilter, v EvaluatorView) (string, error) {
	if !f.OnlyUnscored {
		return "", nil
	}
	if v.FieldID != "" {
		return v.FieldID, nil
	}
	index, err := loadFields(ctx, tx, env.TenantID, env.ProjectID)
	if err != nil {
		return "", err
	}
	return index.byName[v.Name].ID, nil
}

// Estimate is what a run of a filter would do.
type Estimate struct {
	// Matching is the traces with activity in the window, whatever the other filters.
	Matching int64
	// Turns is the turns the run would take and Examined the ones read to estimate the rest.
	Turns, Examined, MaxTurns int
	Skipped                   []ReasonCount
	InputTokens               int64
	// Partial is true when the window holds more than is read: only its newest turns are counted.
	Partial bool
}

// Estimate counts the turns a run would take and, from a sample of them, how many it would skip and about how many
// input tokens it would send. It calls no model.
func (j *Judge) Estimate(ctx context.Context, c tenant.Context, projectID, environmentID, evaluatorID string, filter RunFilter) (out Estimate, err error) {
	filter, effective, err := j.prepare(ctx, c.TenantID, filter)
	if err != nil {
		return out, err
	}
	if out.MaxTurns, err = limitOf(effective, 0); err != nil {
		return out, err
	}
	err = j.withEvaluator(ctx, c, projectID, environmentID, evaluatorID, func(ctx context.Context, tx db.TenantTx, env db.Environment, v EvaluatorView) error {
		if err := usable(v); err != nil {
			return err
		}
		counted, err := countTurns(ctx, tx, env, filter)
		if err != nil {
			return err
		}
		out.Matching, out.Partial = counted.Traces, counted.Spans > maxScannedSpans
		unscored, err := unscoredOf(ctx, tx, env, filter, v)
		if err != nil {
			return err
		}
		traces, err := selectTraces(ctx, tx, env, filter, unscored)
		if err != nil {
			return err
		}
		examined := sample(traces, sampleTurns)
		out.Turns, out.Examined = len(traces), len(examined)
		return j.weigh(ctx, tx, env, v, examined, &out)
	})
	return out, err
}

// weigh builds the prompts of the examined turns and scales what they give to every turn.
func (j *Judge) weigh(ctx context.Context, tx db.TenantTx, env db.Environment, v EvaluatorView, examined []string, out *Estimate) error {
	skipped := map[string]int64{}
	var tokens int64
	for batch := range slices.Chunk(examined, materialBatch) {
		keys := slicesx.Map(batch, func(id string) TurnKey { return TurnKey{TraceID: id} })
		materials, err := j.turns.ReadTurns(ctx, tx, env, keys)
		if err != nil {
			return err
		}
		for _, key := range keys {
			size, skip, err := weighTurn(v, materials, key)
			if err != nil {
				return err
			}
			if skip != "" {
				skipped[skip]++
			}
			tokens += size
		}
	}
	out.InputTokens = scaled(tokens, out.Examined, out.Turns)
	out.Skipped = []ReasonCount{}
	for reason, n := range skipped {
		out.Skipped = append(out.Skipped, ReasonCount{Status: RunItemSkipped, Reason: reason, Count: scaled(n, out.Examined, out.Turns)})
	}
	slices.SortFunc(out.Skipped, func(a, b ReasonCount) int { return strings.Compare(a.Reason, b.Reason) })
	return nil
}

// weighTurn is the input tokens of the request of one turn, or why it is skipped.
func weighTurn(v EvaluatorView, materials map[TurnKey]TurnMaterial, key TurnKey) (tokens int64, skip string, err error) {
	prompt, skip, err := promptOf(v.Instructions, v.field(), materials, key)
	if err != nil || skip != "" {
		return 0, skip, err
	}
	tokens, err = tokensOf(prompt, v.FieldType)
	return tokens, "", err
}

// promptOf is the prompt of one turn, or why it is skipped.
func promptOf(instructions string, field fieldOf, materials map[TurnKey]TurnMaterial, key TurnKey) (prompt, skip string, err error) {
	m, ok := materials[key]
	if !ok {
		return "", SkipNoTurn, nil
	}
	mark, err := randx.String(markLength, randx.Alphanumeric)
	if err != nil {
		return "", "", err
	}
	prompt, skip = buildPrompt(instructions, field, m, mark)
	return prompt, skip, nil
}

// Preview is the prompt of one turn as a model would get it; Prompt is "" when the turn would be skipped.
type Preview struct {
	Prompt, SkipReason string
	InputTokens        int64
}

// PreviewPrompt builds the prompt of a turn with the prompt in use, or with instructions when given. It calls no model.
func (j *Judge) PreviewPrompt(ctx context.Context, c tenant.Context, projectID, environmentID, evaluatorID, turnRef string,
	instructions *string,
) (out Preview, err error) {
	key, ok := parseRef(turnRef)
	if instructions != nil && !isBlank(*instructions) {
		if err := checkInstructions(*instructions); err != nil {
			return out, err
		}
	}
	err = j.withEvaluator(ctx, c, projectID, environmentID, evaluatorID, func(ctx context.Context, tx db.TenantTx, env db.Environment, v EvaluatorView) error {
		if !ok {
			return apierr.NewNotFound(turnNotFoundMessage)
		}
		materials, err := j.turns.ReadTurns(ctx, tx, env, []TurnKey{key})
		if err != nil {
			return err
		}
		if _, found := materials[key]; !found {
			return apierr.NewNotFound(turnNotFoundMessage)
		}
		out.Prompt, out.SkipReason, err = promptOf(previewText(v, instructions), v.field(), materials, key)
		if err != nil {
			return err
		}
		out.InputTokens, err = tokensOf(out.Prompt, v.FieldType)
		return err
	})
	return out, err
}

// previewText is the prompt a preview shows: the one given, the built-in one when it is empty, else the one in use.
func previewText(v EvaluatorView, instructions *string) string {
	switch {
	case instructions == nil:
		return v.Instructions
	case !isBlank(*instructions):
		return *instructions
	case v.BuiltIn:
		return internalPrompt(v.Name)
	}
	return v.Instructions
}

// NewRun is a run to launch.
type NewRun struct {
	EvaluatorID, ConnectionID, Model string
	Filter                           RunFilter
	// Expected is what the person saw; a run that would use something else is not created.
	Expected Expected
}

// Expected is what a launch expects the run to use. A nil field is not checked.
type Expected struct {
	// Version is the number of the prompt of the evaluator; a pointer to nil is the built-in prompt.
	Version **int
	// BaseURL is the address of the connection.
	BaseURL *string
}

// validModel reports whether a trimmed text can be the name of a model.
func validModel(model string) bool {
	return model != "" && len(model) <= maxModelLength && textx.IsStorable(model)
}

// Launch fixes the turns of the filter and queues their judging with the prompt in use.
func (j *Judge) Launch(ctx context.Context, c tenant.Context, projectID, environmentID string, n NewRun) (Run, error) {
	model := strings.TrimSpace(n.Model)
	var issues issueSet
	if !validModel(model) {
		issues.add(modelNameMessage, "model")
	}
	if err := issues.err(); err != nil {
		return Run{}, err
	}
	if !textx.IsStorable(n.EvaluatorID) {
		return Run{}, apierr.NewNotFound(evaluatorNotFoundMessage)
	}
	if !textx.IsStorable(n.ConnectionID) {
		return Run{}, apierr.NewNotFound(connectionNotFoundMessage)
	}
	filter, effective, err := j.prepare(ctx, c.TenantID, n.Filter)
	if err != nil {
		return Run{}, err
	}
	n.Filter, n.Model = filter, model
	traces, err := j.choose(ctx, c, projectID, environmentID, n)
	if err != nil {
		return Run{}, err
	}
	id := uuid.NewString()
	var out Run
	scope, err := j.environment(ctx, c, projectID, environmentID, false, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := create(ctx, tx, env, c, effective, id, n, traces); err != nil {
			return err
		}
		out, err = readRun(ctx, tx, env, id)
		return err
	})
	if err != nil {
		return Run{}, err
	}
	// After the commit: an execution that was closing has closed, so this starts a new one.
	_, err = j.kind.Start(ctx, scope, struct{}{}, c.AuditRef())
	return out, err
}

// choose checks a launch and picks its turns in a read of its own, so that no lock is held while the window is read.
func (j *Judge) choose(ctx context.Context, c tenant.Context, projectID, environmentID string, n NewRun) (traces []string, err error) {
	err = j.withEvaluator(ctx, c, projectID, environmentID, n.EvaluatorID, func(ctx context.Context, tx db.TenantTx, env db.Environment, v EvaluatorView) error {
		if err := canRun(ctx, tx, env, n.ConnectionID); err != nil {
			return err
		}
		if err := usable(v); err != nil {
			return err
		}
		unscored, err := unscoredOf(ctx, tx, env, n.Filter, v)
		if err != nil {
			return err
		}
		traces, err = selectTraces(ctx, tx, env, n.Filter, unscored)
		if err != nil || len(traces) > 0 {
			return err
		}
		return apierr.NewInvalid(noTurnMessage, "filter")
	})
	return traces, err
}

// canRun is a domain error when the project stores no text or has no such connection.
func canRun(ctx context.Context, tx db.TenantTx, env db.Environment, connectionID string) error {
	stores, err := storesText(ctx, tx, env.TenantID, env.ProjectID)
	if err != nil {
		return err
	}
	if !stores {
		return apierr.NewConflict(noStoredTextMessage)
	}
	return requireConnection(ctx, tx, env.TenantID, env.ProjectID, connectionID)
}

// create writes a run and its turns.
func create(ctx context.Context, tx db.TenantTx, env db.Environment, c tenant.Context, effective limits.Effective,
	id string, n NewRun, traces []string,
) error {
	row, err := lockEvaluatorRow(ctx, tx, env.TenantID, env.ProjectID, n.EvaluatorID)
	if err != nil {
		return err
	}
	// Again under the lock: the connection or the setting may have changed since the turns were chosen.
	if err := canRun(ctx, tx, env, n.ConnectionID); err != nil {
		return err
	}
	v, err := fieldOfRun(ctx, tx, env, c, effective, row)
	if err != nil {
		return err
	}
	if err := checkExpected(ctx, tx, env, n, v); err != nil {
		return err
	}
	versionID, err := runVersion(ctx, tx, row, v)
	if err != nil {
		return err
	}
	if err := lockQueue(ctx, tx, env.EnvironmentID); err != nil {
		return err
	}
	return addRun(ctx, tx, env, c, id, versionID, n, traces)
}

// checkExpected is a CONFLICT when the run would not use what the launch expects.
func checkExpected(ctx context.Context, tx db.TenantTx, env db.Environment, n NewRun, v EvaluatorView) error {
	if want := n.Expected.Version; want != nil {
		var used *int
		if v.Version != nil {
			used = &v.Version.Version
		}
		if (used == nil) != (*want == nil) || used != nil && *used != **want {
			return apierr.NewConflict(promptChangedMessage)
		}
	}
	if n.Expected.BaseURL == nil {
		return nil
	}
	used, err := lockedBaseURL(ctx, tx, env, n.ConnectionID)
	if err != nil {
		return err
	}
	if used != *n.Expected.BaseURL {
		return apierr.NewConflict(addressChangedMessage)
	}
	return nil
}

func addRun(ctx context.Context, tx db.TenantTx, env db.Environment, c tenant.Context, id, versionID string, n NewRun,
	traces []string,
) error {
	filter, err := json.Marshal(n.Filter)
	if err != nil {
		return fmt.Errorf("encode filter: %w", err)
	}
	requestedBy := c.AuditRef()
	err = judgeQueries(tx).InsertRun(ctx, InsertRunParams{
		ID: id, TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, EvaluatorVersionID: versionID,
		LlmConnectionID: &n.ConnectionID, Model: n.Model, Filter: filter, RequestedBy: &requestedBy,
	})
	if err != nil {
		return fmt.Errorf("insert run: %w", err)
	}
	return insertTurns(ctx, tx, InsertRunItemsParams{
		RunID: id, TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceIds: traces,
	})
}

// fieldOfRun is the evaluator with its field, which a built-in evaluator creates at its first run, hidden from the
// people who annotate.
func fieldOfRun(ctx context.Context, tx db.TenantTx, env db.Environment, c tenant.Context, effective limits.Effective,
	row Evaluator,
) (EvaluatorView, error) {
	v, err := readEvaluator(ctx, tx, env.TenantID, env.ProjectID, row.ID)
	if err != nil {
		return v, err
	}
	if v.FieldID != "" {
		return v, usable(v)
	}
	if err := lockActive(ctx, tx, env.ProjectID); err != nil {
		return v, err
	}
	index, err := loadFields(ctx, tx, env.TenantID, env.ProjectID)
	if err != nil {
		return v, err
	}
	f, found := index.byName[v.Name]
	if found && (f.ValueType != v.FieldType || f.AppliesTo != AppliesAnswer) {
		return v, apierr.NewConflict(fieldTakenMessage)
	}
	if !found {
		position, err := checkRoom(ctx, tx, effective, env.TenantID, env.ProjectID)
		if err != nil {
			return v, err
		}
		createdBy := c.AuditRef()
		f, err = insert(ctx, tx, InsertScoreConfigParams{
			ID: uuid.NewString(), TenantID: env.TenantID, ProjectID: env.ProjectID, Name: v.Name, ValueType: v.FieldType,
			AppliesTo: AppliesAnswer, Description: v.FieldDescription, Position: position, Annotatable: false, CreatedBy: &createdBy,
		})
		if err != nil {
			return v, err
		}
	}
	err = judgeQueries(tx).SetEvaluatorField(ctx, SetEvaluatorFieldParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, ID: row.ID, ConfigID: &f.ID,
	})
	if err != nil {
		return v, fmt.Errorf("set evaluator field: %w", err)
	}
	v.FieldID, v.FieldName, v.FieldDescription, v.FieldArchived = f.ID, f.Name, f.Description, f.ArchivedAt != nil
	return v, usable(v)
}

// runVersion is the version a run points to: the one in use, or the stored copy of the built-in text.
func runVersion(ctx context.Context, tx db.TenantTx, e Evaluator, v EvaluatorView) (string, error) {
	if v.Version != nil {
		return v.Version.ID, nil
	}
	stored, ok, err := builtInVersion(ctx, tx, FindBuiltInVersionParams{
		TenantID: e.TenantID, ProjectID: e.ProjectID, EvaluatorID: e.ID, Instructions: v.Instructions,
	})
	if err != nil || ok {
		return stored.ID, err
	}
	stored, err = addVersion(ctx, tx, e, v.Instructions, nil)
	return stored.ID, err
}

// endOfTime is a time after every run: the position before the first page.
var endOfTime = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

func runsParams(env db.Environment, limit int32) ListRunsParams {
	return ListRunsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, BeforeAt: endOfTime,
		RowLimit: limit,
	}
}

// runsOf turns rows into runs and counts their turns.
func runsOf(ctx context.Context, tx db.TenantTx, env db.Environment, rows []ListRunsRow) ([]Run, error) {
	ids := slicesx.Map(rows, func(r ListRunsRow) string { return r.ID })
	counted, err := judgeQueries(tx).RunCounts(ctx, RunCountsParams{TenantID: env.TenantID, ProjectID: env.ProjectID, RunIds: ids})
	if err != nil {
		return nil, fmt.Errorf("count turns of runs: %w", err)
	}
	counts := map[string]*RunCounts{}
	for _, id := range ids {
		counts[id] = &RunCounts{Reasons: []ReasonCount{}}
	}
	for _, n := range counted {
		counts[n.RunID].add(n.Status, n.Reason, n.Turns, n.InputTokens, n.OutputTokens)
	}
	out := make([]Run, len(rows))
	for i, r := range rows {
		filter, err := runs.Decode[RunFilter](r.Filter)
		if err != nil {
			return nil, err
		}
		status, stop := runStatus(r.FinishedAt != nil, r.CancelRequestedAt != nil, *counts[r.ID])
		out[i] = Run{
			ID: r.ID, EvaluatorID: r.EvaluatorID, EvaluatorName: r.EvaluatorName,
			Version: PromptVersion{
				ID: r.VersionID, Version: int(r.Version), Instructions: r.Instructions, CreatedBy: r.VersionCreatedBy,
				CreatedAt: r.VersionCreatedAt,
			},
			ConnectionID: r.LlmConnectionID, ConnectionName: r.ConnectionName, Model: r.Model, Filter: filter,
			RequestedBy: r.RequestedBy, CreatedAt: r.CreatedAt, FinishedAt: r.FinishedAt, Status: status, StopReason: stop,
			Counts: *counts[r.ID],
		}
	}
	return out, nil
}

// readRun is one run of the environment, or a NOT_FOUND domain error.
func readRun(ctx context.Context, tx db.TenantTx, env db.Environment, id string) (Run, error) {
	p := runsParams(env, 1)
	p.ID = &id
	rows, err := runRows(ctx, tx, p)
	if err != nil {
		return Run{}, err
	}
	if len(rows) == 0 {
		return Run{}, apierr.NewNotFound(runNotFoundMessage)
	}
	out, err := runsOf(ctx, tx, env, rows)
	if err != nil {
		return Run{}, err
	}
	return out[0], nil
}

// onRun runs fn on one run of an environment of the caller.
func (j *Judge) onRun(ctx context.Context, c tenant.Context, projectID, environmentID, runID string, snapshot bool,
	fn func(context.Context, db.TenantTx, db.Environment) error,
) (runs.Scope, error) {
	if !textx.IsStorable(runID) {
		return runs.Scope{}, apierr.NewNotFound(runNotFoundMessage)
	}
	return j.environment(ctx, c, projectID, environmentID, snapshot, fn)
}

// Get is one run. Reading an unfinished one also makes sure something works on it, in case its execution failed.
func (j *Judge) Get(ctx context.Context, c tenant.Context, projectID, environmentID, runID string) (out Run, err error) {
	scope, err := j.onRun(ctx, c, projectID, environmentID, runID, true, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		out, err = readRun(ctx, tx, env, runID)
		return err
	})
	if err != nil || out.FinishedAt != nil {
		return out, err
	}
	_, err = j.kind.Start(ctx, scope, struct{}{}, "")
	return out, err
}

// Cancel stops an unfinished run; what it scored stays. A finished run is returned as it is.
func (j *Judge) Cancel(ctx context.Context, c tenant.Context, projectID, environmentID, runID string) (out Run, err error) {
	_, err = j.onRun(ctx, c, projectID, environmentID, runID, false, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		err := judgeQueries(tx).CancelRun(ctx, CancelRunParams{
			TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ID: runID,
		})
		if err != nil {
			return fmt.Errorf("cancel run: %w", err)
		}
		out, err = readRun(ctx, tx, env, runID)
		return err
	})
	return out, err
}

// RunPage is a page of runs.
type RunPage struct {
	Items      []Run
	NextCursor *string
}

// List returns the runs of an environment, newest first.
func (j *Judge) List(ctx context.Context, c tenant.Context, projectID, environmentID, cursor string, limit int) (out RunPage, err error) {
	after := pageCursor{At: endOfTime}
	if cursor != "" {
		if after, err = decodePageCursor(cursor); err != nil {
			return out, err
		}
	}
	_, err = j.environment(ctx, c, projectID, environmentID, true, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		p := runsParams(env, wire.Int32(min(limit, maxPage)+1))
		p.BeforeAt, p.BeforeID = after.At, after.ID
		rows, err := runRows(ctx, tx, p)
		if err != nil {
			return err
		}
		page := pagecursor.Cut(rows, limit, func(last ListRunsRow) string {
			return pagecursor.Encode(pageCursor{At: last.CreatedAt, ID: last.ID})
		})
		out.NextCursor = page.Next
		out.Items, err = runsOf(ctx, tx, env, page.Items)
		return err
	})
	return out, err
}

// maxPage is the largest page of runs and turns.
const maxPage = 100

// RunItem is one turn of a run.
type RunItem struct {
	TraceID, Status, Reason   string
	Attempts                  int
	InputTokens, OutputTokens int64
}

// RunItemPage is a page of the turns of a run.
type RunItemPage struct {
	Items      []RunItem
	NextCursor *string
}

// Items returns the turns of a run by trace id, of one state when status is given.
func (j *Judge) Items(ctx context.Context, c tenant.Context, projectID, environmentID, runID, status, cursor string, limit int) (out RunItemPage, err error) {
	if !textx.IsStorable(cursor) {
		return out, invalidCursor()
	}
	_, err = j.onRun(ctx, c, projectID, environmentID, runID, true, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		run, err := readRun(ctx, tx, env, runID)
		if err != nil {
			return err
		}
		p := ListRunItemsParams{
			TenantID: env.TenantID, ProjectID: env.ProjectID, RunID: runID, After: cursor, RowLimit: wire.Int32(min(limit, maxPage) + 1),
		}
		if status != "" {
			p.Status = &status
		}
		rows, err := judgeQueries(tx).ListRunItems(ctx, p)
		if err != nil {
			return fmt.Errorf("list turns of run: %w", err)
		}
		page := pagecursor.Cut(rows, limit, func(last ListRunItemsRow) string { return last.TraceID })
		out.NextCursor = page.Next
		out.Items = slicesx.Map(page.Items, func(r ListRunItemsRow) RunItem { return runItemOf(r, run.FinishedAt != nil) })
		return nil
	})
	return out, err
}

func runItemOf(r ListRunItemsRow, finished bool) RunItem {
	out := RunItem{
		TraceID: r.TraceID, Status: r.Status, Attempts: int(r.Attempts), InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
	}
	if r.Reason != nil {
		out.Reason = *r.Reason
	}
	if r.Status == runItemClaimed {
		out.Status = RunItemRunning
		if finished {
			out.Status = RunItemPending
		}
	}
	return out
}

// isNotFound reports a NOT_FOUND domain error.
func isNotFound(err error) bool {
	domain, ok := errors.AsType[*apierr.Error](err)
	return ok && domain.Code == apierr.NotFound
}
