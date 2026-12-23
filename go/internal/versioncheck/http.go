package versioncheck

import (
	"context"
	"net/http"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

type releaseBody struct {
	Version     string `json:"version"`
	PublishedAt string `json:"publishedAt" format:"date-time"`
	NotesURL    string `json:"notesUrl"`
}

type advisoryBody struct {
	Severity string `json:"severity" enum:"low,medium,high,critical"`
	FixedIn  string `json:"fixedIn"`
	URL      string `json:"url"`
}

type statusBody struct {
	Enabled        bool   `json:"enabled" doc:"False when the check is off or the build has no version."`
	CurrentVersion string `json:"currentVersion"`
	// CheckedAt is null, as latest, outdated and supported are, until there is an answer about the running version.
	CheckedAt  *string                   `json:"checkedAt" nullable:"true" format:"date-time"`
	Latest     api.Nullable[releaseBody] `json:"latest"`
	Outdated   *bool                     `json:"outdated" nullable:"true"`
	Supported  *bool                     `json:"supported" nullable:"true"`
	Advisories []advisoryBody            `json:"advisories" nullable:"false" doc:"Security advisories that affect the running version, most severe first."`
	UpgradeURL string                    `json:"upgradeUrl"`
}

type statusOutput struct{ Body statusBody }

// Register declares the operations of the version check on a.
func Register(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "getVersionCheck", Method: http.MethodGet, Path: "/version-check", Tags: []string{"Instance"},
		Summary: "Whether the running version is outdated, unsupported or has a security advisory",
		Description: "Instance admins only. The last answer of the daily version check, read from the database: this request " +
			"never calls the license server.",
		Audience: api.AudienceInternal, Status: api.StatusDone,
	}, guard.InstanceAdmin(), svc.getVersionCheck)
}

func (s *Service) getVersionCheck(ctx context.Context, _ guard.SessionUser, _ *struct{}) (*statusOutput, error) {
	current, err := s.status(ctx)
	if err != nil {
		return nil, err
	}
	return &statusOutput{Body: bodyOf(current)}, nil
}

func bodyOf(s status) statusBody {
	body := statusBody{
		Enabled: s.enabled, CurrentVersion: s.currentVersion, CheckedAt: wire.ISOPtr(s.checkedAt),
		Outdated: s.answer.Outdated, Supported: s.answer.Supported, Advisories: []advisoryBody{},
	}
	latest := ""
	if r := s.answer.Latest; r != nil {
		latest = r.Version
		body.Latest = api.Some(releaseBody{Version: r.Version, PublishedAt: wire.ISO(time.Unix(*r.PublishedAt, 0)), NotesURL: r.NotesURL})
	}
	for _, adv := range s.answer.Advisories {
		body.Advisories = append(body.Advisories, advisoryBody(adv))
	}
	body.UpgradeURL = upgradeURL(latest)
	return body
}
