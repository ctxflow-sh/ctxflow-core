package evals

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/llm"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/textx"
)

// The states of a run.
const (
	RunQueued    = "queued"    // no turn was taken yet
	RunRunning   = "running"   // turns are being judged
	RunCompleted = "completed" // every turn is scored, skipped or failed
	RunCancelled = "cancelled" // stopped by a person: what was scored stays
	RunFailed    = "failed"    // stopped by a reason no other turn could pass (see Stop*)
)

// The states of a turn of a run.
const (
	RunItemPending = "pending"
	RunItemRunning = "running"
	RunItemScored  = "scored"
	RunItemSkipped = "skipped"
	RunItemFailed  = "failed"
	// runItemClaimed is how a running turn is stored.
	runItemClaimed = "claimed"
)

// Why a turn failed. The last three of the first group are retried a few times before the turn fails.
const (
	FailInvalidAnswer   = "invalid_answer"
	FailModelRefused    = "model_refused"
	FailProviderRefused = "provider_refused"
	FailRateLimited     = "rate_limited"
	FailTimeout         = "timeout"
	FailUnavailable     = "unavailable"
	FailInterrupted     = "interrupted"
	FailScoreRefused    = "score_refused"

	// The reasons that stop the whole run.
	StopKeyRejected       = "key_rejected"
	StopNeedsNewKey       = "needs_new_key"
	StopModelNotFound     = "model_not_found"
	StopAddressRefused    = "address_refused"
	StopConnectionDeleted = "connection_deleted"
	StopTextStorageOff    = "text_storage_off"
	StopFieldArchived     = "field_archived"
	// StopModelTimeout ends a run whose model does not answer in time: see maxTimeoutSteps and FailUnanswered.
	StopModelTimeout = "model_timeout"
	// StopPreparationFailed ends a run whose next turns cannot be read, so that it does not hold back the runs after it.
	StopPreparationFailed = "preparation_failed"
)

var stopReasons = []string{
	StopKeyRejected, StopNeedsNewKey, StopModelNotFound, StopAddressRefused, StopConnectionDeleted, StopTextStorageOff,
	StopFieldArchived, StopModelTimeout, StopPreparationFailed,
}

const (
	// maxItemAttempts is how many times a turn is taken before it fails.
	maxItemAttempts = 5
	// maxTimeoutAttempt is the last attempt after which a call that timed out is not sent again: every such call may
	// be billed.
	maxTimeoutAttempt = 2
	// maxTimeoutSteps is how many steps in a row may have calls time out and none answered before the run ends.
	maxTimeoutSteps = 3
	// maxPrepareAttempts is the attempts of a turn after which a preparation that fails ends the run.
	maxPrepareAttempts = 3
	// maxModelLength is the longest model name.
	maxModelLength = 200
	// defaultRunWindow is the window of a run with no `from`; maxRunWindow the longest one.
	defaultRunWindow = 7 * 24 * time.Hour
	maxRunWindow     = 366 * 24 * time.Hour
	// retryWaitBase and retryWaitMax bound the wait before turns that a provider could not take are tried again.
	retryWaitBase = 2 * time.Second
	retryWaitMax  = time.Minute
)

// RunFilter is which turns a run judges: the newest ones of the window.
type RunFilter struct {
	From  time.Time `json:"from"`
	To    time.Time `json:"to"`
	Agent string    `json:"agent,omitempty"`
	// OnlyUnscored leaves out the turns that have a current score of the field.
	OnlyUnscored bool `json:"onlyUnscored"`
	// Limit is the most turns.
	Limit int `json:"limit"`
}

// normalized fills the window of a filter and checks it.
func (f RunFilter) normalized(now time.Time) (RunFilter, error) {
	var issues issueSet
	if f.To.IsZero() {
		f.To = now
	}
	if f.From.IsZero() {
		f.From = f.To.Add(-defaultRunWindow)
	}
	switch {
	case !f.From.Before(f.To):
		issues.add("from must be before to", "filter", "from")
	case f.To.Sub(f.From) > maxRunWindow:
		issues.add("the window is at most 366 days", "filter", "from")
	}
	if !textx.IsStorable(f.Agent) {
		issues.add(unstorableMessage, "filter", "agent")
	}
	f.From, f.To = f.From.UTC(), f.To.UTC()
	return f, issues.err()
}

// runStatus is the state of a run from its marks and the turns counted.
func runStatus(finished, cancelled bool, c RunCounts) (status string, stopReason string) {
	if !finished {
		if c.Scored+c.Skipped+c.Failed+c.started == 0 {
			return RunQueued, ""
		}
		return RunRunning, ""
	}
	if cancelled {
		return RunCancelled, ""
	}
	for _, r := range c.Reasons {
		if r.Status == RunItemFailed && slices.Contains(stopReasons, r.Reason) {
			return RunFailed, r.Reason
		}
	}
	return RunCompleted, ""
}

// ReasonCount is the turns of a state with one reason.
type ReasonCount struct {
	Status, Reason string
	Count          int64
}

// RunCounts are the turns of a run by state. A running turn counts as pending.
type RunCounts struct {
	Total, Pending, Scored, Skipped, Failed int64
	InputTokens, OutputTokens               int64
	Reasons                                 []ReasonCount
	// started counts the pending turns that were taken at least once.
	started int64
}

// add counts a group of turns.
func (c *RunCounts) add(status, reason string, turns, inputTokens, outputTokens int64) {
	c.Total += turns
	c.InputTokens += inputTokens
	c.OutputTokens += outputTokens
	switch status {
	case RunItemScored:
		c.Scored += turns
	case RunItemSkipped:
		c.Skipped += turns
	case RunItemFailed:
		c.Failed += turns
	default:
		c.Pending += turns
		if status == runItemClaimed || reason != "" {
			c.started += turns
		}
	}
	if reason != "" && (status == RunItemSkipped || status == RunItemFailed) {
		c.Reasons = append(c.Reasons, ReasonCount{Status: status, Reason: reason, Count: turns})
	}
}

// failureOf says what a failed call means: the reason, whether it stops the run and whether the turn is tried again.
func failureOf(err error) (reason string, stop, retry bool) {
	switch {
	case errors.Is(err, llm.ErrKeyRejected):
		return StopKeyRejected, true, false
	case errors.Is(err, llm.ErrModelNotFound):
		return StopModelNotFound, true, false
	case errors.Is(err, llm.ErrRefusedAddress):
		return StopAddressRefused, true, false
	case errors.Is(err, llm.ErrRateLimited):
		return FailRateLimited, false, true
	case errors.Is(err, llm.ErrTimeout):
		return FailTimeout, false, true
	case errors.Is(err, llm.ErrUnavailable):
		return FailUnavailable, false, true
	case errors.Is(err, llm.ErrRefusal):
		return FailModelRefused, false, false
	case errors.Is(err, llm.ErrInvalidAnswer):
		return FailInvalidAnswer, false, false
	default:
		return FailProviderRefused, false, false
	}
}

// retryWait is the wait before a turn is tried again after its given attempt: what the provider asks, or twice as long
// each time, at most retryWaitMax.
func retryWait(attempt int, asked time.Duration) time.Duration {
	wait := retryWaitBase << min(max(attempt-1, 0), maxItemAttempts)
	return min(max(wait, asked), retryWaitMax)
}

// sample is at most limit of the items, spread evenly over them.
func sample(items []string, limit int) []string {
	if len(items) <= limit {
		return items
	}
	out := make([]string, limit)
	for i := range out {
		out[i] = items[i*len(items)/limit]
	}
	return out
}

// scaled is n counted over examined items, for total items.
func scaled(n int64, examined, total int) int64 {
	if examined == 0 {
		return 0
	}
	return (n*int64(total) + int64(examined)/2) / int64(examined)
}

// parseRef reads a turn ref, "traceId-spanId".
func parseRef(ref string) (TurnKey, bool) {
	trace, span, ok := strings.Cut(ref, "-")
	if !ok || trace == "" || span == "" || !textx.IsStorable(ref) {
		return TurnKey{}, false
	}
	return TurnKey{TraceID: trace, SpanID: span}, true
}
