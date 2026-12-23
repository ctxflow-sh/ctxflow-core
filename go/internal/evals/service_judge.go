package evals

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/llmconnections"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/llm"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// The runs are worked by one background execution per environment, the oldest run first. A step takes a few turns: it
// reserves them and builds their prompts in a transaction, asks the model with none open, and saves the scores and the
// states in a second one. No prompt, text or answer goes into the input, the cursor, an error or the log.

const (
	// judgeKind is the background kind of the runs.
	judgeKind = "evals.judge"
	// judgeBatch is the turns of a step, asked at the same time.
	judgeBatch = 4
	// callTimeout is how long one call of a model may take.
	callTimeout = 40 * time.Second
	// judgeStepTimeout bounds a step: the two calls a turn may take, and the writes.
	judgeStepTimeout = 100 * time.Second
	// judgeClaimSeconds is how long a turn is reserved: as long as the step is.
	judgeClaimSeconds = int32((judgeStepTimeout + 10*time.Second) / time.Second)
)

type judgeStep = runs.StepResult[judgeCursor, struct{}]

// judgeCursor is what a step hands to the next: how many steps in a row, of one run, had calls time out and
// none answered.
type judgeCursor struct {
	RunID    string `json:"runId,omitempty"`
	Timeouts int    `json:"timeouts,omitempty"`
}

type judgeInput = runs.StepInput[struct{}, judgeCursor]

func (j *Judge) kindDef() runs.Kind[struct{}, judgeCursor, struct{}] {
	return runs.Kind[struct{}, judgeCursor, struct{}]{
		Name: judgeKind, Level: runs.Environment, OwnQueue: true, StepTimeout: judgeStepTimeout,
		External: runs.External(j.prepareStep, j.work, j.save),
	}
}

// judgeCall is one turn to ask the model about.
type judgeCall struct {
	traceID, prompt string
	attempt         int
}

// outcome is what a step found out about one turn.
type outcome struct {
	traceID, status, reason string
	attempt                 int
	number                  *float64
	like                    *bool
	comment                 string
	input, output           int64
	wait                    time.Duration
	// untried gives the turn back without counting the attempt: its model was never called.
	untried bool
}

// triesLeft reports whether a turn that failed for a passing reason may be asked again.
func triesLeft(reason string, attempt int) bool {
	if reason == FailTimeout {
		return attempt < maxTimeoutAttempt
	}
	return attempt < maxItemAttempts
}

// stepJob is the work of a step: the run, the turns to ask about and the ones already settled. A run id of "" is a
// step with no run to work.
type stepJob struct {
	tenantID, projectID, environmentID, runID, connectionID, model, configID, evaluatorID, valueType string
	calls                                                                                            []judgeCall
	done                                                                                             []outcome
	// stop is the reason that ends the run, "" while it goes on.
	stop string
	// answered is set when the model answered a call of the step, timedOut when a call timed out.
	answered, timedOut bool
}

// prepareStep reserves the next turns of the oldest unfinished run and builds their prompts.
func (j *Judge) prepareStep(ctx context.Context, t runs.Tx, _ judgeInput) (stepJob, error) {
	tx, env, err := t.Environment()
	if err != nil {
		return stepJob{}, err
	}
	run, ok, err := oldestRun(ctx, tx, env)
	if err != nil || !ok {
		return stepJob{}, err
	}
	job := stepJob{
		tenantID: env.TenantID, projectID: env.ProjectID, environmentID: env.EnvironmentID, runID: run.ID, model: run.Model,
		configID:    run.ConfigID,
		evaluatorID: run.EvaluatorID, valueType: run.ValueType,
	}
	stores, err := storesText(ctx, tx, env.TenantID, env.ProjectID)
	if err != nil {
		return stepJob{}, err
	}
	switch {
	case !stores:
		job.stop = StopTextStorageOff
	case run.LlmConnectionID == nil:
		job.stop = StopConnectionDeleted
	case run.FieldArchivedAt != nil:
		job.stop = StopFieldArchived
	default:
		job.connectionID = *run.LlmConnectionID
	}
	claimed, err := judgeQueries(tx).ClaimItems(ctx, ClaimItemsParams{RunID: run.ID, Batch: judgeBatch, ClaimSeconds: judgeClaimSeconds})
	if err != nil {
		return stepJob{}, fmt.Errorf("claim turns: %w", err)
	}
	field := fieldOf{name: run.FieldName, description: run.FieldDescription, valueType: run.ValueType}
	// The turns are read in a savepoint of their own: when that fails, the claim and its attempt stay, so that a run
	// whose turns can never be read ends.
	var filled stepJob
	err = tx.Savepoint(ctx, func(ctx context.Context, in db.TenantTx) error {
		filled, err = j.fill(ctx, in, env, job, run.Instructions, field, claimed)
		return err
	})
	if err == nil {
		return filled, nil
	}
	if ctx.Err() != nil {
		return stepJob{}, err
	}
	j.log.WarnContext(ctx, "turns of an evaluator run not read", "run", run.ID, "error", err.Error())
	return unread(job, claimed), nil
}

// unread settles the claimed turns that could not be read: they are tried again, and the run ends once one of them has
// no try left.
func unread(job stepJob, claimed []ClaimItemsRow) stepJob {
	for _, c := range claimed {
		if int(c.Attempts) >= maxPrepareAttempts {
			job.stop = StopPreparationFailed
		}
	}
	for _, c := range claimed {
		o := outcome{traceID: c.TraceID, status: RunItemPending, attempt: int(c.Attempts), wait: retryWait(int(c.Attempts), 0)}
		if job.stop != "" {
			o.status = RunItemFailed
		}
		o.reason = StopPreparationFailed
		job.done = append(job.done, o)
	}
	return job
}

// fill settles the claimed turns that are not to be sent and builds the prompts of the others.
func (j *Judge) fill(ctx context.Context, tx db.TenantTx, env db.Environment, job stepJob, instructions string, field fieldOf,
	claimed []ClaimItemsRow,
) (stepJob, error) {
	traces := make([]string, len(claimed))
	for i, c := range claimed {
		traces[i] = c.TraceID
	}
	hiddenIDs, err := hiddenTraces(ctx, tx, env, traces)
	if err != nil {
		return job, err
	}
	hidden := make(map[string]bool, len(hiddenIDs))
	for _, id := range hiddenIDs {
		hidden[id] = true
	}
	var keys []TurnKey
	attempts := map[string]int{}
	for _, c := range claimed {
		attempt := int(c.Attempts)
		settle := func(status, reason string) {
			job.done = append(job.done, outcome{traceID: c.TraceID, status: status, reason: reason, attempt: attempt})
		}
		switch {
		case hidden[c.TraceID]:
			settle(RunItemSkipped, SkipUnderErasure)
		case job.stop != "":
			settle(RunItemFailed, job.stop)
		case attempt > maxItemAttempts:
			settle(RunItemFailed, FailInterrupted)
		default:
			keys = append(keys, TurnKey{TraceID: c.TraceID})
			attempts[c.TraceID] = attempt
		}
	}
	if len(keys) == 0 {
		return job, nil
	}
	materials, err := j.turns.ReadTurns(ctx, tx, env, keys)
	if err != nil {
		return job, err
	}
	for _, key := range keys {
		prompt, skip, err := promptOf(instructions, field, materials, key)
		if err != nil {
			return job, err
		}
		if skip != "" {
			job.done = append(job.done, outcome{traceID: key.TraceID, status: RunItemSkipped, reason: skip})
			continue
		}
		job.calls = append(job.calls, judgeCall{traceID: key.TraceID, prompt: prompt, attempt: attempts[key.TraceID]})
	}
	return job, nil
}

// openStop is the reason that stops a run when its connection cannot be opened, or "" for another failure.
func openStop(err error) string {
	switch {
	case isNotFound(err):
		return StopConnectionDeleted
	case errors.Is(err, llmconnections.ErrNeedsNewKey):
		return StopNeedsNewKey
	case errors.Is(err, llm.ErrKeyRejected):
		return StopKeyRejected
	case errors.Is(err, llm.ErrRefusedAddress), errors.Is(err, llm.ErrRejected):
		return StopAddressRefused
	}
	return ""
}

// work asks the model about the turns of the step, all at the same time.
func (j *Judge) work(ctx context.Context, job stepJob) (stepJob, error) {
	if len(job.calls) == 0 {
		return job, nil
	}
	caller := tenant.Context{TenantID: job.tenantID, ProjectID: job.projectID}
	client, _, err := j.models.Open(ctx, caller, job.projectID, job.connectionID)
	if err != nil {
		return j.unopened(job, err)
	}
	answers := make([]outcome, len(job.calls))
	var wg sync.WaitGroup
	for i, c := range job.calls {
		again := func(ctx context.Context) (bool, string) { return j.stillWanted(ctx, job, c.traceID) }
		wg.Go(func() { answers[i] = ask(ctx, client, job.model, job.valueType, c, again) })
	}
	wg.Wait()
	// A process that is stopping, or a step that lost its claim, saves nothing: the turns are taken again.
	if err := ctx.Err(); err != nil {
		return job, err
	}
	job.answered, job.timedOut = heard(answers)
	for _, a := range answers {
		if a.status == RunItemFailed && job.stop == "" && slices.Contains(stopReasons, a.reason) {
			job.stop = a.reason
		}
		job.done = append(job.done, a)
	}
	return job, nil
}

// unopened settles the turns of a step whose connection cannot be opened.
func (j *Judge) unopened(job stepJob, err error) (stepJob, error) {
	if job.stop = openStop(err); job.stop == "" {
		return job, err
	}
	// A command may have another secret than the server: it leaves the turns for the server.
	left := j.fromCommand && job.stop == StopNeedsNewKey
	if left {
		job.stop = ""
	}
	for _, c := range job.calls {
		o := outcome{traceID: c.traceID, status: RunItemFailed, reason: job.stop}
		if left {
			o.status, o.untried = RunItemPending, true
		}
		job.done = append(job.done, o)
	}
	return job, nil
}

// heard reports what the calls of a step heard from the model: an answer of any kind, a time out, or neither.
func heard(answers []outcome) (answered, timedOut bool) {
	for _, a := range answers {
		answered = answered || a.status == RunItemScored || a.reason == FailInvalidAnswer || a.reason == FailModelRefused
		timedOut = timedOut || a.reason == FailTimeout
	}
	return answered, timedOut
}

// countTimeouts follows the steps in a row of a run in which calls timed out and none was answered, and ends the run at
// maxTimeoutSteps: a model that answers no turn is not paid for the whole run. An answer starts the count again; a step
// with neither an answer nor a time out leaves it as it is.
func countTimeouts(before *judgeCursor, job *stepJob) judgeCursor {
	out := judgeCursor{RunID: job.runID}
	if before != nil && before.RunID == job.runID {
		out.Timeouts = before.Timeouts
	}
	switch {
	case job.answered:
		out.Timeouts = 0
		return out
	case !job.timedOut:
		return out
	}
	out.Timeouts++
	if out.Timeouts < maxTimeoutSteps || job.stop != "" {
		return out
	}
	job.stop = StopModelTimeout
	for i, o := range job.done {
		if o.reason == FailTimeout {
			job.done[i].status, job.done[i].reason, job.done[i].wait = RunItemFailed, StopModelTimeout, 0
		}
	}
	return out
}

// stillWanted reports, in a short read, whether the turn may be sent once more: its trace is not under an erasure and
// its run has not ended. When it may not, it says why the turn is skipped, or "" to leave it pending. A read that fails
// sends nothing.
func (j *Judge) stillWanted(ctx context.Context, job stepJob, traceID string) (bool, string) {
	caller := tenant.Context{TenantID: job.tenantID, ProjectID: job.projectID}
	wanted, skip := false, ""
	err := j.svc.inEnvironment(ctx, caller, job.projectID, job.environmentID, false, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		hidden, err := hiddenTraces(ctx, tx, env, []string{traceID})
		if err != nil {
			return err
		}
		if len(hidden) > 0 {
			skip = SkipUnderErasure
			return nil
		}
		wanted, err = isRunOpen(ctx, tx, env, job.runID)
		return err
	})
	if err != nil {
		j.log.WarnContext(ctx, "turn of an evaluator run not checked", "run", job.runID, "error", err.Error())
		return false, ""
	}
	return wanted, skip
}

// modelAnswer is the answer the schema asks for.
type modelAnswer struct {
	Reason string `json:"reason"`
	Value  any    `json:"value"`
}

// ask asks a model about one turn, and once more when its answer does not match the schema and again allows it.
func ask(ctx context.Context, client *llm.Client, model, valueType string, c judgeCall,
	again func(context.Context) (bool, string),
) outcome {
	out := outcome{traceID: c.traceID, attempt: c.attempt}
	complete := func() (llm.Response, error) {
		ctx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		res, err := client.Complete(ctx, llm.Request{Model: model, Prompt: c.prompt, Schema: answerSchema(valueType)})
		usage := res.Usage
		if failed, ok := errors.AsType[*llm.Error](err); ok {
			usage = failed.Usage
			out.wait = max(out.wait, failed.RetryAfter)
		}
		out.input += int64(usage.InputTokens)
		out.output += int64(usage.OutputTokens)
		return res, err
	}
	res, err := complete()
	if errors.Is(err, llm.ErrInvalidAnswer) && !errors.Is(err, llm.ErrRefusal) {
		wanted, skip := again(ctx)
		if !wanted {
			out.wait = 0
			out.status = RunItemPending
			if skip != "" {
				out.status, out.reason = RunItemSkipped, skip
			}
			return out
		}
		res, err = complete()
	}
	if err == nil {
		return answered(out, valueType, res)
	}
	reason, _, retry := failureOf(err)
	out.status, out.reason = RunItemFailed, reason
	if retry && triesLeft(reason, c.attempt) {
		out.status, out.wait = RunItemPending, retryWait(c.attempt, out.wait)
		return out
	}
	out.wait = 0
	return out
}

// answered reads the value and the reason of an answer that matches the schema.
func answered(out outcome, valueType string, res llm.Response) outcome {
	out.wait = 0
	answer, err := runs.Decode[modelAnswer](res.Object)
	number, isNumber := answer.Value.(float64)
	word, isWord := answer.Value.(string)
	switch {
	case err == nil && valueType == TypeNumber && isNumber:
		out.number = &number
	case err == nil && valueType == TypeLike && isWord:
		like := word == "like"
		out.like = &like
	default:
		out.status, out.reason = RunItemFailed, FailInvalidAnswer
		return out
	}
	out.status, out.comment = RunItemScored, keptReason(answer.Reason)
	return out
}

// save writes the scores and the states of the turns of a step, and ends the run and the execution when nothing is left.
func (j *Judge) save(ctx context.Context, t runs.Tx, in judgeInput, job stepJob) (judgeStep, error) {
	tx, env, err := t.Environment()
	if err != nil {
		return judgeStep{}, err
	}
	out := judgeStep{}
	if job.runID != "" {
		out.Cursor = countTimeouts(in.Cursor, &job)
		if err := j.store(ctx, tx, env, &job); err != nil {
			return out, err
		}
		for _, o := range job.done {
			out.Wait = max(out.Wait, o.wait)
		}
		if job.stop != "" {
			out.Wait = 0
		}
		if j.fromCommand {
			out.Wait = max(out.Wait, commandStepGap)
		}
	}
	more, err := unfinishedRuns(ctx, tx, env)
	if err != nil || more {
		return out, err
	}
	// Under the lock of the launches, so that none commits between this answer and the end of the execution.
	if err := lockQueue(ctx, tx, env.EnvironmentID); err != nil {
		return out, err
	}
	more, err = unfinishedRuns(ctx, tx, env)
	out.Finished = !more
	return out, err
}

func (j *Judge) store(ctx context.Context, tx db.TenantTx, env db.Environment, job *stepJob) error {
	if err := j.writeScores(ctx, tx, env, job); err != nil {
		return err
	}
	for _, o := range job.done {
		p := StoreItemParams{
			RunID: job.runID, TraceID: o.traceID, Status: o.status, InputTokens: o.input, OutputTokens: o.output,
		}
		if o.reason != "" {
			p.Reason = &o.reason
		}
		if o.untried {
			p.Untried = 1
		}
		if err := judgeQueries(tx).StoreItem(ctx, p); err != nil {
			return fmt.Errorf("store turn: %w", err)
		}
	}
	if err := failUnansweredRun(ctx, tx, job.runID); err != nil {
		return err
	}
	return closeRunIfDone(ctx, tx, job.runID, job.stop != "")
}

// writeScores writes the scores of the answered turns as the evaluator, and marks the turns whose score was refused.
func (j *Judge) writeScores(ctx context.Context, tx db.TenantTx, env db.Environment, job *stepJob) error {
	var entries []Entry
	var at []int
	for i, o := range job.done {
		if o.status != RunItemScored {
			continue
		}
		at = append(at, i)
		entries = append(entries, Entry{
			TraceID: o.traceID, FieldID: job.configID, Number: o.number, Like: o.like, Comment: o.comment,
			Source: SourceJudge, Author: job.evaluatorID,
		})
	}
	if len(entries) == 0 {
		return nil
	}
	failed, err := j.svc.WriteEach(ctx, tx, env, BatchOptions{EvaluatorRunID: &job.runID}, entries)
	if err != nil {
		return err
	}
	for _, f := range failed {
		o := &job.done[at[f.Index]]
		switch {
		case f.Erased:
			o.status, o.reason = RunItemSkipped, SkipUnderErasure
		case f.Summary == archivedSummary:
			o.status, o.reason, job.stop = RunItemFailed, StopFieldArchived, StopFieldArchived
		default:
			o.status, o.reason = RunItemFailed, FailScoreRefused
		}
	}
	return nil
}
