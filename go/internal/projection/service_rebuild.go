package projection

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
)

// Rebuild re-projects the ledger into `span` and its child tables, batch by batch (the use case behind `ctxflow span
// rebuild` and the background rebuild). It runs until no chain is pending: a chain can become pending again during the
// run (a server of another projection version that appends to it drops its tag), so the chains are listed again after
// each pass. Several runs can work on the same database at once: a chain is taken with a compare-and-set, and a run
// that loses it leaves it to the winner.

const (
	// chainLimit is the upper bound of the chains listed in one pass (the lister takes a limit).
	chainLimit int32 = 1_000_000
	// DefaultBatchSize is the ledger events per transaction when the caller does not choose.
	DefaultBatchSize = 1000
	// progressEvery is the batches between two progress lines of one chain.
	progressEvery = 20
	// maxRebuildsPerChain is the walks of one chain a run makes before it leaves it alone: the first one and, when the
	// tag changed during it, one restart. A chain that is pending again after that is being reset by something else (a
	// server or a run of another projection version, each dropping the tag of the other), and rebuilding it again
	// would never end.
	maxRebuildsPerChain = 2
)

// RebuildOptions are the choices of one rebuild run.
type RebuildOptions struct {
	// Environment limits the run to this environment (nil: all).
	Environment *string
	// Project limits the run to this project (nil: all).
	Project *string
	// All projects every chain again from its first event, once (the later passes list only pending chains).
	All bool
	// Dry lists what would be rebuilt, writes nothing and does not loop.
	Dry bool
	// BatchSize is the ledger events per transaction.
	BatchSize int
}

// RebuildHooks are what a rebuild reports to its caller.
type RebuildHooks struct {
	// Info receives progress lines.
	Info func(line string)
	// Error receives the errors of a chain (the run goes on with the other chains).
	Error func(line string)
}

// RebuildSummary is what a rebuild run did.
type RebuildSummary struct {
	// Chains is the chains this run rebuilt to the end (dry run: chains that would be).
	Chains int
	Events int
	Spans  int
	// Failed is the chains whose last attempt failed.
	Failed int
	// Unsettled is the chains left alone after maxRebuildsPerChain rebuilds, because they were pending again.
	Unsettled int
	// Pending is the chains still pending in the last listing (failed, lost, unsettled, or pending again).
	Pending int
	// Stopped says the run was stopped by its context.
	Stopped bool
}

// plan is what to do for one chain.
type plan struct {
	chain  chain
	behind bool
	// coversAll says a catch-up from the first event writes everything with this code.
	coversAll bool
	// again says a separate re-projection follows the catch-up.
	again bool
	// force starts the re-projection whatever the cursor says (`--all`).
	force bool
	// seen is the cursor values the plan was made from (startRebuild compares with them).
	seen seenState
}

// run is what the steps below share.
type run struct {
	s       *Service
	options RebuildOptions
	hooks   RebuildHooks
	// stop is cancelled to stop the run after the current batch; work is the context of the database calls, which a
	// stop does not cancel, so the batch in flight ends.
	stop     context.Context
	work     context.Context
	total    RebuildSummary
	failures map[string]string
	lost     map[string]struct{}
	rebuilds map[string]int
}

func label(c chain) string { return c.TenantID + "/" + c.ProjectID + "/" + c.EnvironmentID }

func (r *run) stopping() bool { return r.stop.Err() != nil }

// describeError is one line for an error: its first line, no query, no stack trace.
func describeError(err error) string {
	line, _, _ := strings.Cut(err.Error(), "\n")
	return line
}

// isDriverError says whether the error comes from the driver or the network (connection refused, closed, ended, timed
// out) and not from the database. It says nothing about one chain (every other chain would fail the same way), so it
// aborts the run.
func isDriverError(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		strings.Contains(err.Error(), "failed to connect")
}

// plan reads the state of a chain and decides what the run does for it (nil: nothing).
func (r *run) plan(c chain, all bool) (*plan, error) {
	state, err := r.s.state(r.work, c)
	if err != nil {
		return nil, err
	}
	behind := state.LastSeq < state.HeadSeq
	coversAll := behind && state.LastSeq == 0
	ours := state.ProjectionTag != nil && *state.ProjectionTag == ProjectionTag
	again := !coversAll && (all || state.RebuildSeq != nil || !ours)
	if !behind && !again {
		return nil, nil
	}
	var toCatchUp, toProject int64
	if behind {
		toCatchUp = state.HeadSeq - state.LastSeq
	}
	// A cursor whose tag is not ours starts from zero: startRebuild resets it.
	var from int64
	if ours && state.RebuildSeq != nil {
		from = *state.RebuildSeq
	}
	if again {
		toProject = state.HeadSeq - from
	}
	would := ""
	if r.options.Dry {
		would = "would rebuild "
	}
	r.info(fmt.Sprintf("  %s%s: ~%d events to catch up, ~%d to project again", would, label(c), toCatchUp, toProject))
	if r.options.Dry {
		r.total.Events += int(toCatchUp + toProject)
	}
	return &plan{
		chain: c, behind: behind, coversAll: coversAll, again: again, force: all,
		seen: seenState{ProjectionTag: state.ProjectionTag, RebuildSeq: state.RebuildSeq},
	}, nil
}

func (r *run) info(line string) {
	if r.hooks.Info != nil {
		r.hooks.Info(line)
	}
}

// walk runs batches of one cursor until its walk is over; ended is false when the run was stopped first.
func (r *run) walk(c chain, which cursorWhich) (end walkEnd, ended bool, err error) {
	batches, events := 0, 0
	for !r.stopping() {
		b, end, err := r.s.batch(r.work, c, r.options.BatchSize, which, ProjectionTag)
		if err != nil {
			return "", false, err
		}
		if end != "" {
			return end, true, nil
		}
		batches++
		events += b.events
		r.total.Events += b.events
		r.total.Spans += b.spans
		if batches%progressEvery == 0 {
			r.info(fmt.Sprintf("    %s (%s): seq %d, %d events", label(c), which, b.lastSeq, events))
		}
	}
	return "", false, nil
}

// fail records the failure of a chain and goes on with the others. An error of the driver or the network
// (isDriverError) is returned and ends the run.
func (r *run) fail(c chain, err error) error {
	if isDriverError(err) {
		return err
	}
	message := describeError(err)
	r.failures[label(c)] = message
	if r.hooks.Error != nil {
		r.hooks.Error(label(c) + ": " + message)
	}
	return nil
}

// lose records that another run has the chain.
func (r *run) lose(c chain) {
	if _, ok := r.lost[label(c)]; ok {
		return
	}
	r.lost[label(c)] = struct{}{}
	r.info("  " + label(c) + ": handled by another run, left to it (not a failure).")
}

// planAll reads the state of each chain; the chains with nothing to do, or that fail, are left out.
func (r *run) planAll(chains []chain, all bool) ([]*plan, error) {
	var plans []*plan
	for _, c := range chains {
		if r.stopping() {
			break
		}
		p, err := r.plan(c, all)
		if err != nil {
			if err := r.fail(c, err); err != nil {
				return nil, err
			}
			continue
		}
		if p != nil {
			plans = append(plans, p)
		}
	}
	return plans, nil
}

// mark marks one chain before it is walked; false when a run that changed its cursor since the plan has it.
func (r *run) mark(p *plan) (bool, error) {
	if err := r.s.ensureCursor(r.work, p.chain); err != nil {
		return false, err
	}
	switch {
	case p.coversAll:
		return true, r.s.markProjected(r.work, p.chain, ProjectionTag)
	case p.again:
		var seen *seenState
		if !p.force {
			seen = &p.seen
		}
		started, err := r.s.startRebuild(r.work, p.chain, ProjectionTag, seen)
		if err != nil {
			return false, err
		}
		if !started {
			r.lose(p.chain)
		}
		return started, nil
	}
	return true, nil
}

// markAll marks every chain before the first one is walked, so an interrupted run (or a default run after it)
// continues the work of the chains it did not reach instead of starting again. A chain whose cursor changed since the
// plan is left to the run that changed it.
func (r *run) markAll(plans []*plan) ([]*plan, error) {
	var marked []*plan
	for _, p := range plans {
		if r.stopping() {
			break
		}
		ok, err := r.mark(p)
		if err != nil {
			if err := r.fail(p.chain, err); err != nil {
				return nil, err
			}
			continue
		}
		if ok {
			marked = append(marked, p)
		}
	}
	return marked, nil
}

// walked is how a walk of one chain ended.
type walked string

const (
	walkedDone    walked = "done"
	walkedLost    walked = "lost"
	walkedReset   walked = "reset"
	walkedStopped walked = "stopped"
)

// walkChain walks the cursors of one chain: how it ended (the first walk that does not end done ends it).
func (r *run) walkChain(p *plan) (walked, error) {
	if p.behind {
		ended, err := r.walkOne(p.chain, whichLastSeq)
		if err != nil || ended != walkedDone {
			return ended, err
		}
	}
	if p.again {
		return r.walkOne(p.chain, whichRebuildSeq)
	}
	return walkedDone, nil
}

func (r *run) walkOne(c chain, which cursorWhich) (walked, error) {
	end, ended, err := r.walk(c, which)
	switch {
	case err != nil:
		return "", err
	case !ended:
		return walkedStopped, nil
	}
	return walked(end), nil
}

// countRebuild counts one more rebuild of a chain (a finished walk, or a reset that starts it again).
func (r *run) countRebuild(c chain) int {
	r.rebuilds[label(c)]++
	return r.rebuilds[label(c)]
}

// left is how this run left one chain.
type left string

const (
	leftRebuilt   left = "rebuilt"
	leftLost      left = "lost"
	leftUnsettled left = "unsettled"
	leftStopped   left = "stopped"
)

// rebuildChain walks one chain. When the projection of the chain was invalidated during the walk (its tag is not ours:
// an append of another version), it plans and starts the chain again, until maxRebuildsPerChain walks are made; then
// it leaves the chain unsettled.
func (r *run) rebuildChain(first *plan) (left, error) {
	p := first
	for {
		ended, err := r.walkChain(p)
		if err != nil {
			return "", err
		}
		switch ended {
		case walkedStopped:
			return leftStopped, nil
		case walkedLost:
			return leftLost, nil
		case walkedDone:
			r.countRebuild(p.chain)
			return leftRebuilt, nil
		case walkedReset:
			// The projection tag changed: the chain starts again below.
		}
		if r.countRebuild(p.chain) >= maxRebuildsPerChain {
			return leftUnsettled, nil
		}
		r.info("  " + label(p.chain) + ": the projection tag changed during the rebuild; starting the chain again.")
		next, err := r.plan(p.chain, false)
		if err != nil {
			return "", err
		}
		if next == nil {
			return leftLost, nil
		}
		started, err := r.markAll([]*plan{next})
		if err != nil {
			return "", err
		}
		if len(started) == 0 {
			return leftLost, nil
		}
		p = started[0]
	}
}

// walkAll walks the marked chains; it returns how many this run rebuilt to the end (a stop ends it early).
func (r *run) walkAll(plans []*plan) (int, error) {
	rebuilt := 0
	for _, p := range plans {
		if r.stopping() {
			break
		}
		l, err := r.rebuildChain(p)
		if err != nil {
			if err := r.fail(p.chain, err); err != nil {
				return rebuilt, err
			}
			continue
		}
		if l == leftStopped {
			break
		}
		if l == leftLost {
			r.lose(p.chain)
		}
		if l != leftRebuilt {
			continue
		}
		delete(r.failures, label(p.chain))
		delete(r.lost, label(p.chain))
		rebuilt++
	}
	return rebuilt, nil
}

// pass is one pass over the listed chains. It returns how many chains it rebuilt (a dry run: 0).
func (r *run) pass(chains []chain, all bool) (int, error) {
	plans, err := r.planAll(chains, all)
	if err != nil {
		return 0, err
	}
	if r.options.Dry {
		r.total.Chains += len(plans)
		return 0, nil
	}
	marked, err := r.markAll(plans)
	if err != nil {
		return 0, err
	}
	rebuilt, err := r.walkAll(marked)
	r.total.Chains += rebuilt
	return rebuilt, err
}

// announce says how many chains are in scope (the first listing) or how many became pending again (a later one).
func (r *run) announce(passes, count int) {
	if passes > 1 {
		r.info(fmt.Sprintf("span rebuild: pass %d: %d chain(s) pending.", passes, count))
		return
	}
	dry := ""
	if r.options.Dry {
		dry = " (dry run)"
	}
	r.info(fmt.Sprintf("span rebuild: %d chain(s) in scope%s.", count, dry))
}

func (r *run) settled(c chain) bool { return r.rebuilds[label(c)] >= maxRebuildsPerChain }

// workable are the listed chains this run works on in the next pass: all but the ones it rebuilt maxRebuildsPerChain
// times already (those are said once and left alone). A chain another run took is listed again too: startRebuild
// resumes a walk that is running (it never starts it from zero again), and a chain whose tag was dropped meanwhile is
// started.
func (r *run) workable(chains []chain, said map[string]struct{}) []chain {
	var work []chain
	for _, c := range chains {
		if !r.settled(c) {
			work = append(work, c)
			continue
		}
		if _, ok := said[label(c)]; !ok {
			said[label(c)] = struct{}{}
			r.info(fmt.Sprintf("  %s: rebuilt %d times and pending again; something else resets it (a server or a run of another version). Left alone.", label(c), maxRebuildsPerChain))
		}
	}
	return work
}

// Rebuild re-projects the pending chains (all chains in the first pass with options.All), listing again after each
// pass while this run made progress (rebuilt at least one chain). It ends when nothing is pending, when a pass rebuilds
// nothing (every chain failed, or another run has them), or when ctx is cancelled (after the current batch). A chain
// that fails does not stop the others (Failed); a chain another run took is left to it; a chain that keeps coming back
// is left alone (Unsettled). Pending is the count of chains still pending in a last listing, so a caller can come back
// later. It returns an error when the database cannot be listed or reached. Safe to run in several processes at once.
func (s *Service) Rebuild(ctx context.Context, options RebuildOptions, hooks RebuildHooks) (RebuildSummary, error) {
	r := &run{
		s: s, options: options, hooks: hooks, stop: ctx, work: context.WithoutCancel(ctx),
		failures: map[string]string{}, lost: map[string]struct{}{}, rebuilds: map[string]int{},
	}
	passes := 0
	said := map[string]struct{}{}
	all := options.All
	for {
		listed, err := s.listChains(r.work, ProjectionTag, all, options.Project, options.Environment, chainLimit)
		if err != nil {
			return r.total, err
		}
		chains := r.workable(listed, said)
		if len(chains) == 0 {
			if passes == 0 {
				r.info("span rebuild: 0 chain(s) in scope.")
			}
			break
		}
		passes++
		r.announce(passes, len(chains))
		rebuilt, err := r.pass(chains, all)
		if err != nil {
			return r.total, err
		}
		all = false
		if options.Dry || r.stopping() || rebuilt == 0 {
			break
		}
	}
	return r.finish()
}

// finish lists once more what is still pending (a dry run lists what it listed, so it says the same) and totals the
// run.
func (r *run) finish() (RebuildSummary, error) {
	options := r.options
	pending, err := r.s.listChains(r.work, ProjectionTag, options.Dry && options.All, options.Project, options.Environment, chainLimit)
	if err != nil {
		return r.total, err
	}
	summary := r.total
	summary.Failed = len(r.failures)
	for _, c := range pending {
		if r.settled(c) {
			summary.Unsettled++
		}
	}
	summary.Pending = len(pending)
	summary.Stopped = r.stopping()
	return summary, nil
}
