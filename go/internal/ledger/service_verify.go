package ledger

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
)

// A verification of the chain in the background: the kind "ledger.verify" of platform/runs. Each step is one short
// transaction that checks a range of seq with the rules of the synchronous check (VerifyState) and stores where it
// stopped; the next step goes on from the stored cursor, in any process, after a restart too.

// VerifyKind is the name of the kind of the background verification.
const VerifyKind = "ledger.verify"

// The phases of a verification. The phase an execution reports is the one its next step works on, except the first:
// "floor" shows from the end of the first step until the first step of the chain ends.
const (
	// PhaseFloor reads the floor and the head of the chain: the first step.
	PhaseFloor = "floor"
	// PhaseChain checks the events from the floor to the head that the first step read, verifyStepPages pages per step.
	PhaseChain = "chain"
	// PhaseHead checks that the end of the walk is the head the verification started with: the last step.
	PhaseHead = "head"
)

// verifyStepPages is how many pages of readPageSize events a step checks: 50,000 events, a few seconds of one transaction.
const verifyStepPages = 50

// VerifyFailure is the first thing a verification found wrong.
type VerifyFailure struct {
	Seq    int64  `json:"seq"`
	Reason string `json:"reason"`
}

// VerifyResult is the final result of a verification: what the execution stores in its result.
type VerifyResult struct {
	// OK is false when Failure is set.
	OK bool `json:"ok"`
	// Checked is the events checked.
	Checked int64 `json:"checked"`
	// UpTo is the last event the verification covers: the head when it started (or the floor, when the retention
	// removed that head while it ran).
	UpTo int64 `json:"upTo"`
	// Floor is the seq of the retention floor at the end; nil for a chain never cut.
	Floor *int64 `json:"floor"`
	// FloorRaised is set when the retention raised the floor above the events still to check while the verification
	// ran: it went on from the new floor, so the events before it were not all checked.
	FloorRaised bool           `json:"floorRaised"`
	Failure     *VerifyFailure `json:"failure,omitempty"`
}

// VerifyNote is what a running verification reports besides its progress.
type VerifyNote struct {
	// LastSeq is the last event checked.
	LastSeq int64 `json:"lastSeq"`
}

type verifyFloor struct {
	Seq        int64     `json:"seq"`
	Hash       string    `json:"hash"`
	ReceivedAt time.Time `json:"receivedAt"`
}

// verifyCursor is where the next step goes on.
type verifyCursor struct {
	// Stage is the phase the next step works on.
	Stage string `json:"stage"`
	// Floor is the retention floor in force; nil for a chain never cut.
	Floor *verifyFloor `json:"floor,omitempty"`
	// HeadSeq and HeadHash are the head when the verification started: where it ends.
	HeadSeq  int64   `json:"headSeq"`
	HeadHash *string `json:"headHash"`
	// Next is the seq the next step checks first and PrevHash the hash of the event before it.
	Next     int64   `json:"next"`
	PrevHash *string `json:"prevHash"`
	// Checked and Total count the events checked and the events to check; Total falls when the floor rises.
	Checked int64 `json:"checked"`
	Total   int64 `json:"total"`
	Raised  bool  `json:"raised"`
}

type verifyStep = runs.StepResult[verifyCursor, VerifyResult]

// VerifyKindDef is the kind of the background verification, for runs.Register.
func (s *Service) VerifyKindDef() runs.Kind[struct{}, verifyCursor, VerifyResult] {
	return runs.Kind[struct{}, verifyCursor, VerifyResult]{
		Name: VerifyKind, Level: runs.Environment, Phases: []string{PhaseFloor, PhaseChain, PhaseHead},
		Step: s.verifyStep,
	}
}

func (s *Service) verifyStep(ctx context.Context, tx runs.Tx, in runs.StepInput[struct{}, verifyCursor]) (verifyStep, error) {
	dbtx, env, err := tx.Environment()
	if err != nil {
		return verifyStep{}, err
	}
	c := Context{TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID}
	switch {
	case in.Cursor == nil:
		return startVerify(ctx, dbtx, c)
	case in.Cursor.Stage == PhaseChain:
		return checkChainRange(ctx, dbtx, c, *in.Cursor)
	default:
		return closeVerify(*in.Cursor), nil
	}
}

// startVerify reads the floor and the head: the walk goes from the floor to this head.
func startVerify(ctx context.Context, tx db.TenantTx, c Context) (verifyStep, error) {
	floor, err := readFloor(ctx, tx, c)
	if err != nil {
		return verifyStep{}, err
	}
	head, err := readHead(ctx, tx, c)
	if err != nil {
		return verifyStep{}, err
	}
	cur := verifyCursor{Stage: PhaseChain, HeadSeq: head.Seq, HeadHash: head.Hash, Next: 1}
	if floor != nil {
		cur.Floor = &verifyFloor{Seq: floor.Seq, Hash: floor.Hash, ReceivedAt: floor.ReceivedAt}
		cur.Next = floor.Seq + 1
		hash := floor.Hash
		cur.PrevHash = &hash
		cur.Total = max(head.Seq-floor.Seq, 0)
	} else {
		cur.Total = head.Seq
	}
	return verifyStep{Phase: PhaseFloor, Total: &cur.Total, Cursor: cur}, nil
}

// checkChainRange checks up to verifyStepPages pages of events from the cursor. A retention cut that ran since the last step
// moved the floor: events removed ahead of the walk are skipped (the walk goes on from the new floor and says so in its
// result), and a floor behind the walk only changes which resources and scopes may be missing (see NewVerifyState).
func checkChainRange(ctx context.Context, tx db.TenantTx, c Context, cur verifyCursor) (verifyStep, error) {
	floor, err := readFloor(ctx, tx, c)
	if err != nil {
		return verifyStep{}, err
	}
	if floor != nil && (cur.Floor == nil || floor.Seq > cur.Floor.Seq) {
		cur.Floor = &verifyFloor{Seq: floor.Seq, Hash: floor.Hash, ReceivedAt: floor.ReceivedAt}
		if floor.Seq >= cur.Next {
			// The event after the floor must link to the floor's stored hash: the state checks it on that event.
			cur.Total -= floor.Seq - (cur.Next - 1)
			cur.Next = floor.Seq + 1
			hash := floor.Hash
			cur.PrevHash = &hash
			cur.Raised = true
		}
	}
	state, err := resumeVerify(ctx, tx, c, cur)
	if err != nil {
		return verifyStep{}, err
	}
	return walkChain(ctx, tx, c, cur, state)
}

// resumeVerify rebuilds the state of the walk at the cursor: the resource and scope contents between the floor and the
// cursor are read again (one event per UTC day and distinct content, so few), a range that is empty after a floor jump.
func resumeVerify(ctx context.Context, tx db.TenantTx, c Context, cur verifyCursor) (*VerifyState, error) {
	var floor *Floor
	var afterSeq int64
	if cur.Floor != nil {
		floor = &Floor{Seq: cur.Floor.Seq, Hash: cur.Floor.Hash, ReceivedAt: cur.Floor.ReceivedAt}
		afterSeq = cur.Floor.Seq
	}
	var seen SeenContent
	if cur.Next-1 > afterSeq {
		var err error
		if seen, err = readSeenContent(ctx, tx, c, afterSeq, cur.Next-1); err != nil {
			return nil, err
		}
	}
	return ResumeVerifyState(floor, cur.Next, cur.PrevHash, seen), nil
}

// walkChain checks events from the state up to the head of the cursor, a step at most.
func walkChain(ctx context.Context, tx db.TenantTx, c Context, cur verifyCursor, state *VerifyState) (verifyStep, error) {
	for pages := 0; pages < verifyStepPages && state.ExpectedSeq <= cur.HeadSeq; pages++ {
		page, err := readRange(ctx, tx, c, state.ExpectedSeq-1, cur.HeadSeq)
		if err != nil {
			return verifyStep{}, err
		}
		if len(page) == 0 { // rows are missing before the head: the walk ends short of it
			return failVerify(cur, state.ExpectedSeq-1, "chain head mismatch"), nil
		}
		for _, row := range page {
			if f := state.Verify(c, row); f != nil {
				return failVerify(cur, f.Seq, f.Reason), nil
			}
			cur.Checked++
		}
	}
	cur.Next, cur.PrevHash = state.ExpectedSeq, state.PrevHash
	if state.ExpectedSeq > cur.HeadSeq {
		cur.Stage = PhaseHead
	}
	progress := runs.Progress{Phase: phaseOf(cur), Done: cur.Checked, Total: &cur.Total}
	if cur.Checked > 0 {
		progress.Note = VerifyNote{LastSeq: cur.Next - 1}
	}
	return verifyStep{Progress: progress, Cursor: cur}, nil
}

// closeVerify is the last step: the end of the walk must be the head the verification started with. A head the
// retention removed meanwhile (the floor rose past it) cannot be compared: the events after the floor were checked.
func closeVerify(cur verifyCursor) verifyStep {
	length := cur.Next - 1
	if length <= cur.HeadSeq && (length != cur.HeadSeq || !sameText(cur.PrevHash, cur.HeadHash)) {
		return failVerify(cur, length, "chain head mismatch")
	}
	return finishVerify(cur, VerifyResult{OK: true})
}

func failVerify(cur verifyCursor, seq int64, reason string) verifyStep {
	return finishVerify(cur, VerifyResult{Failure: &VerifyFailure{Seq: seq, Reason: reason}})
}

func finishVerify(cur verifyCursor, res VerifyResult) verifyStep {
	res.Checked, res.FloorRaised, res.UpTo = cur.Checked, cur.Raised, cur.HeadSeq
	if cur.Floor != nil {
		res.Floor = &cur.Floor.Seq
		res.UpTo = max(res.UpTo, cur.Floor.Seq)
	}
	return verifyStep{Phase: phaseOf(cur), Done: cur.Checked, Total: &cur.Total, Finished: true, Result: res}
}

// phaseOf is the phase a step reports: the one the cursor says comes next.
func phaseOf(cur verifyCursor) string {
	if cur.Stage == PhaseHead {
		return PhaseHead
	}
	return PhaseChain
}
