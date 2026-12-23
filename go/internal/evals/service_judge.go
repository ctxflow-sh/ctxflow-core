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

type judgeStep = runs.StepResult[struct{}, struct{}]

type judgeInput = runs.StepInput[struct{}, struct{}]

func (j *Judge) kindDef() runs.Kind[struct{}, struct{}, struct{}] {
	return runs.Kind[struct{}, struct{}, struct{}]{
		Name: judgeKind, Level: runs.Environment, StepTimeout: judgeStepTimeout,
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
}

// stepJob is the work of a step: the run, the turns to ask about and the ones already settled. A run id of "" is a
// step with no run to work.
type stepJob struct {
	tenantID, projectID, runID, connectionID, model, configID, evaluatorID, valueType string
	calls                                                                             []judgeCall
	done                                                                              []outcome
	// stop is the reason that ends the run, "" while it goes on.
	stop string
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
		tenantID: env.TenantID, projectID: env.ProjectID, runID: run.ID, model: run.Model, configID: run.ConfigID,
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
	return j.fill(ctx, tx, env, job, run.Instructions, field, claimed)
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
		if job.stop = openStop(err); job.stop == "" {
			return job, err
		}
		for _, c := range job.calls {
			job.done = append(job.done, outcome{traceID: c.traceID, status: RunItemFailed, reason: job.stop})
		}
		return job, nil
	}
	answers := make([]outcome, len(job.calls))
	var wg sync.WaitGroup
	for i, c := range job.calls {
		wg.Go(func() { answers[i] = ask(ctx, client, job.model, job.valueType, c) })
	}
	wg.Wait()
	// A process that is stopping, or a step that lost its claim, saves nothing: the turns are taken again.
	if err := ctx.Err(); err != nil {
		return job, err
	}
	for _, a := range answers {
		if a.status == RunItemFailed && job.stop == "" && slices.Contains(stopReasons, a.reason) {
			job.stop = a.reason
		}
		job.done = append(job.done, a)
	}
	return job, nil
}

// modelAnswer is the answer the schema asks for.
type modelAnswer struct {
	Reason string `json:"reason"`
	Value  any    `json:"value"`
}

// ask asks a model about one turn, and once more when its answer does not match the schema.
func ask(ctx context.Context, client *llm.Client, model, valueType string, c judgeCall) outcome {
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
	if errors.Is(err, llm.ErrInvalidAnswer) {
		res, err = complete()
	}
	if err == nil {
		return answered(out, valueType, res)
	}
	reason, _, retry := failureOf(err)
	out.status, out.reason = RunItemFailed, reason
	if retry && c.attempt < maxItemAttempts {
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
func (j *Judge) save(ctx context.Context, t runs.Tx, _ judgeInput, job stepJob) (judgeStep, error) {
	tx, env, err := t.Environment()
	if err != nil {
		return judgeStep{}, err
	}
	out := judgeStep{}
	if job.runID != "" {
		if err := j.store(ctx, tx, env, &job); err != nil {
			return out, err
		}
		for _, o := range job.done {
			out.Wait = max(out.Wait, o.wait)
		}
		if job.stop != "" {
			out.Wait = 0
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
		if err := judgeQueries(tx).StoreItem(ctx, p); err != nil {
			return fmt.Errorf("store turn: %w", err)
		}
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
