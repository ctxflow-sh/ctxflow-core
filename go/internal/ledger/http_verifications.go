package ledger

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// VerificationNoteBody is what a running verification reports besides its progress.
type VerificationNoteBody struct {
	LastSeq int64 `json:"lastSeq" minimum:"0" doc:"The last event checked."`
}

// VerificationResultBody is the result of a verification that ended: what it found in the chain.
type VerificationResultBody struct {
	OK          bool                          `json:"ok" doc:"True when no event failed."`
	Checked     int64                         `json:"checked" minimum:"0" doc:"Events checked."`
	UpTo        int64                         `json:"upTo" minimum:"0" doc:"The last event the verification covers: the head of the chain when it started."`
	Floor       *int64                        `json:"floor" nullable:"true" minimum:"0" doc:"Sequence number of the retention floor at the end; null for a chain never cut."`
	FloorRaised bool                          `json:"floorRaised" doc:"True when the retention removed events ahead of the check while it ran: it went on from the new floor, so the events from the floor on were checked and the ones before it were not."`
	Error       api.Nullable[VerifyErrorBody] `json:"error" doc:"The first failure; null when ok."`
}

// VerificationBody is one verification of the chain, running or ended.
type VerificationBody struct {
	ID          string                               `json:"id" doc:"Id of the verification."`
	Status      string                               `json:"status" enum:"queued,running,succeeded,failed" doc:"queued: waiting for a process to take it. running: in progress. succeeded: the check ended, see result for what it found. failed: the check itself could not finish, see error."`
	Paused      bool                                 `json:"paused" doc:"True when the verification is running but nothing has worked on it for a while (the server sleeps while nobody is active); it continues from where it stopped at the next activity."`
	Phase       *string                              `json:"phase" nullable:"true" enum:"floor,chain,head" doc:"floor: reads the floor and the head. chain: checks the events. head: checks that the end of the chain is the head. Null before the first step."`
	PhaseIndex  int                                  `json:"phaseIndex" minimum:"0" doc:"Position of the phase, from 1; 0 before the first step."`
	PhaseCount  int                                  `json:"phaseCount" minimum:"0" doc:"Number of phases."`
	Done        int64                                `json:"done" minimum:"0" doc:"Events checked in the phase."`
	Total       *int64                               `json:"total" nullable:"true" minimum:"0" doc:"Events to check in the phase; null when it is not known."`
	Note        api.Nullable[VerificationNoteBody]   `json:"note" doc:"The last event checked, while it runs."`
	Result      api.Nullable[VerificationResultBody] `json:"result" doc:"What the check found; null until it ends."`
	Error       *string                              `json:"error" nullable:"true" doc:"Why the check could not finish, for a failed verification."`
	RequestedAt string                               `json:"requestedAt" format:"date-time" doc:"When it was requested."`
	StartedAt   *string                              `json:"startedAt" nullable:"true" format:"date-time" doc:"When its first step ran."`
	HeartbeatAt *string                              `json:"heartbeatAt" nullable:"true" format:"date-time" doc:"When its last step ended."`
	FinishedAt  *string                              `json:"finishedAt" nullable:"true" format:"date-time" doc:"When it ended."`
}

// VerificationLimitBody is the use of the daily verification limit of the organization.
type VerificationLimitBody struct {
	PerDay    *int64 `json:"perDay" nullable:"true" minimum:"1" doc:"Verifications the organization may start per UTC day; null when there is no limit."`
	UsedToday int64  `json:"usedToday" minimum:"0" doc:"Verifications started today, UTC, by the whole organization."`
	ResetsAt  string `json:"resetsAt" format:"date-time" doc:"When the units are renewed: the start of the next UTC day."`
}

// VerificationsBody is the latest verifications of an environment and the use of the daily limit.
type VerificationsBody struct {
	Verifications []VerificationBody    `json:"verifications" nullable:"false" doc:"The latest verifications, newest first."`
	Limit         VerificationLimitBody `json:"limit" doc:"The daily verification limit of the organization."`
}

func verificationBody(ex runs.Execution) (VerificationBody, error) {
	b := VerificationBody{
		ID: ex.ID, Status: string(ex.Status), Paused: ex.Paused, PhaseIndex: ex.PhaseIndex, PhaseCount: ex.PhaseCount,
		Done: ex.Done, Total: ex.Total, RequestedAt: wire.ISO(ex.RequestedAt), StartedAt: wire.ISOPtr(ex.StartedAt),
		HeartbeatAt: wire.ISOPtr(ex.HeartbeatAt), FinishedAt: wire.ISOPtr(ex.FinishedAt),
	}
	if ex.Phase != "" {
		b.Phase = &ex.Phase
	}
	if ex.Error != "" {
		b.Error = &ex.Error
	}
	if len(ex.Note) > 0 {
		note, err := runs.Decode[VerifyNote](ex.Note)
		if err != nil {
			return VerificationBody{}, err
		}
		b.Note = api.Some(VerificationNoteBody(note))
	}
	if len(ex.Result) > 0 {
		res, err := runs.Decode[VerifyResult](ex.Result)
		if err != nil {
			return VerificationBody{}, err
		}
		result := VerificationResultBody{OK: res.OK, Checked: res.Checked, UpTo: res.UpTo, Floor: res.Floor, FloorRaised: res.FloorRaised}
		if res.Failure != nil {
			result.Error = api.Some(VerifyErrorBody{Seq: res.Failure.Seq, Reason: res.Failure.Reason})
		}
		b.Result = api.Some(result)
	}
	return b, nil
}

type startVerificationInput struct {
	EnvironmentID string `path:"environmentId" minLength:"1"`
}

type startVerificationOutput struct {
	// Status is 202 when the verification was queued and 200 when one was already running and is returned instead.
	Status int
	Body   VerificationBody
}

type getVerificationInput struct {
	EnvironmentID  string `path:"environmentId" minLength:"1"`
	VerificationID string `path:"verificationId" minLength:"1" doc:"The verification: an id from listLedgerVerifications."`
}

type verificationOutput struct{ Body VerificationBody }

type listVerificationsInput struct {
	EnvironmentID string `path:"environmentId" minLength:"1"`
	Limit         int    `query:"limit" minimum:"1" maximum:"50" default:"10" doc:"Verifications to return."`
}

type listVerificationsOutput struct{ Body VerificationsBody }

func requesterOf(actor guard.Actor) Requester {
	r := Requester{ActorID: actor.ID}
	if actor.Kind == guard.ActorUser {
		r.UserID = actor.ID
	}
	return r
}

// registerVerifications declares the verification in the background: start, one, and the latest.
func registerVerifications(a *api.API, v *Verifications, meter Meter) {
	registerStartVerification(a, v, meter)
	registerGetVerification(a, v)
	registerListVerifications(a, v, meter)
}

func registerStartVerification(a *api.API, v *Verifications, meter Meter) {
	api.Register(a, api.Operation{
		ID: "startLedgerVerification", Method: http.MethodPost, Path: "/environments/{environmentId}/ledger/verifications", Tags: []string{ledgerTag},
		Summary: "Start a verification of the evidence chain",
		Description: "Verifies the chain from its retention floor to its head in the background: gapless `seq`, `prev_hash` links, hashes, " +
			"derived columns, resources and scopes, head. It reads the chain in short steps and keeps its progress, so a chain of any size " +
			"is checked, and it continues after a restart. Answers 202 with the verification; poll `getLedgerVerification` for its progress and " +
			"result. When one is already queued or running it answers 200 with that one. Starting one takes a unit of the daily verification " +
			"limit of the organization (429 over it, nothing is read); returning the one that runs takes none. Owners and admins only.",
		SuccessStatus: http.StatusAccepted,
		Audience:      api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject,
		MCP: &api.MCP{Expose: true, Description: "Use it to check that the ledger of an environment has not been altered. It costs one of the daily verifications of the organization, " +
			"unless one is already running. Owners and admins only. Then read `getLedgerVerification` until `status` is `succeeded` or `failed`."},
		Errors: []apierr.Code{apierr.NotFound, apierr.RateLimited},
	}, guard.Can("environment", "update"),
		func(ctx context.Context, t guard.Tenant, in *startVerificationInput) (*startVerificationOutput, error) {
			ex, started, err := v.Start(ctx, t.TenantID, t.ProjectID, in.EnvironmentID, requesterOf(t.Actor), takeVerifyUnitIn(meter, t.TenantID, v.now))
			if err != nil {
				return nil, err
			}
			body, err := verificationBody(ex)
			if err != nil {
				return nil, err
			}
			status := http.StatusOK
			if started {
				status = http.StatusAccepted
			}
			return &startVerificationOutput{Status: status, Body: body}, nil
		})
}

func registerGetVerification(a *api.API, v *Verifications) {
	api.Register(a, api.Operation{
		ID: "getLedgerVerification", Method: http.MethodGet, Path: "/environments/{environmentId}/ledger/verifications/{verificationId}", Tags: []string{ledgerTag},
		Summary:     "One verification of the evidence chain",
		Description: "Its status, the phase it is in with the progress inside the phase, and, once it ended, what it found.",
		Audience:    api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject,
		MCP:    &api.MCP{Expose: true, Description: "Use it to follow a verification that `startLedgerVerification` returned, until `status` is `succeeded` or `failed`."},
		Errors: []apierr.Code{apierr.NotFound},
	}, guard.Can("environment", "read"),
		func(ctx context.Context, t guard.Tenant, in *getVerificationInput) (*verificationOutput, error) {
			ex, err := v.Get(ctx, t.TenantID, t.ProjectID, in.EnvironmentID, in.VerificationID)
			if err != nil {
				return nil, err
			}
			body, err := verificationBody(ex)
			if err != nil {
				return nil, err
			}
			return &verificationOutput{Body: body}, nil
		})
}

func registerListVerifications(a *api.API, v *Verifications, meter Meter) {
	api.Register(a, api.Operation{
		ID: "listLedgerVerifications", Method: http.MethodGet, Path: "/environments/{environmentId}/ledger/verifications", Tags: []string{ledgerTag},
		Summary: "Latest verifications of the evidence chain",
		Description: "The latest verifications of the environment, newest first, and the use of the daily verification limit of the " +
			"organization. The first one is the one that runs, or the last result.",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject,
		MCP:    &api.MCP{Expose: true, Description: "Use it to see the last verification of an environment: when it ran, what it found, and whether one is running now."},
		Errors: []apierr.Code{apierr.NotFound},
		Text:   api.TextOutput{Fields: []string{"id", "status", "requestedAt", "finishedAt", "done", "total", "result.ok"}},
	}, guard.Can("environment", "read"),
		func(ctx context.Context, t guard.Tenant, in *listVerificationsInput) (*listVerificationsOutput, error) {
			list, err := v.List(ctx, t.TenantID, t.ProjectID, in.EnvironmentID, in.Limit)
			if err != nil {
				return nil, err
			}
			usage, err := meter.DailyUsage(ctx, t.TenantID, limits.VerifyPerDay, v.now())
			if err != nil {
				return nil, err
			}
			out := VerificationsBody{
				Verifications: make([]VerificationBody, len(list)),
				Limit:         VerificationLimitBody{PerDay: usage.Limit, UsedToday: usage.Used, ResetsAt: wire.ISO(usage.ResetsAt)},
			}
			for i, ex := range list {
				if out.Verifications[i], err = verificationBody(ex); err != nil {
					return nil, err
				}
			}
			return &listVerificationsOutput{Body: out}, nil
		})
}
