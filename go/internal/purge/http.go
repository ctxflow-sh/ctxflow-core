package purge

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// DeleteResultBody is the answer of a delete route: when the data is erased for good.
type DeleteResultBody struct {
	// PurgeAfter is the time at which the sweep may start.
	PurgeAfter string `json:"purgeAfter" format:"date-time"`
	GraceDays  int    `json:"graceDays"`
}

// ToDeleteResult is the answer of a delete route for something marked deleted.
func ToDeleteResult(m MarkedDeleted) DeleteResultBody {
	return DeleteResultBody{PurgeAfter: wire.ISO(m.PurgeAfter), GraceDays: GraceDays}
}

// RestoreResultBody is the answer of a restore route.
type RestoreResultBody struct {
	Restored bool `json:"restored" enum:"true"`
}

// NowResultBody is the answer of a "delete now" route: the purge is marked and started, and finishes in the
// background.
type NowResultBody struct {
	Purging bool `json:"purging" enum:"true"`
}

// PendingDeletionBody is an environment or a project in its grace period: a restore brings it back until PurgeAfter.
type PendingDeletionBody struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// DeletedAt is the time of the delete.
	DeletedAt string `json:"deletedAt" format:"date-time"`
	// PurgeAfter is the time at which the sweep may start.
	PurgeAfter string `json:"purgeAfter" format:"date-time"`
	// Purging is true when "delete now" was confirmed: it can no longer be restored and is being purged.
	Purging bool `json:"purging"`
}

// ToPendingDeletions maps the pending deletions to their answer; the slice is never nil.
func ToPendingDeletions(in []Pending) []PendingDeletionBody {
	out := make([]PendingDeletionBody, len(in))
	for i, p := range in {
		out[i] = PendingDeletionBody{
			ID: p.ID, Name: p.Name, DeletedAt: wire.ISO(p.DeletedAt), PurgeAfter: wire.ISO(p.PurgeAfter), Purging: p.Purging,
		}
	}
	return out
}

// DeleteImpactBody is what a delete takes with it, as the delete-impact routes answer. Spans is approximate: it is the
// number of ledger events, read from the chain heads instead of counting rows.
type DeleteImpactBody struct {
	// Projects and Environments are the contained counts; null when the scope cannot hold that kind.
	Projects      *int64 `json:"projects" nullable:"true"`
	Environments  *int64 `json:"environments" nullable:"true"`
	Spans         int64  `json:"spans"`
	ActiveAPIKeys int64  `json:"activeApiKeys"`
	// LastIngestAt is the time of the last accepted event; null when nothing was ever ingested.
	LastIngestAt *string `json:"lastIngestAt" nullable:"true"`
}

// ToDeleteImpact maps an Impact to its answer.
func ToDeleteImpact(i Impact) DeleteImpactBody {
	return DeleteImpactBody{
		Projects: i.Projects, Environments: i.Environments, Spans: i.Spans, ActiveAPIKeys: i.ActiveAPIKeys,
		LastIngestAt: wire.ISOPtr(i.LastIngestAt),
	}
}

// DeleteOutput is the response of a delete, shared by the projects and the environments.
type DeleteOutput struct{ Body DeleteResultBody }

// ImpactOutput is the response of a delete or pending impact.
type ImpactOutput struct{ Body DeleteImpactBody }

// NowOutput is the response of a purge now.
type NowOutput struct{ Body NowResultBody }

// RestoreOutput is the response of a restore.
type RestoreOutput struct{ Body RestoreResultBody }
