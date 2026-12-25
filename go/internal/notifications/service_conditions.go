package notifications

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/instance"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
)

// trueConditions returns the conditions that are true now for v: their own, those of the instance for an instance
// administrator, and those of the active organization.
func (s *Service) trueConditions(ctx context.Context, v Viewer) ([]Notification, error) {
	out := []Notification{}
	if !v.EmailVerified {
		out = append(out, emailNotification(v.UserID, v.Email, time.Now()))
	}
	if v.InstanceAdmin {
		found, err := s.instanceConditions(ctx)
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	if v.TenantID == "" {
		return out, nil
	}
	quota, ok, err := s.quotaCondition(ctx, v.TenantID)
	if err != nil {
		return nil, err
	}
	if ok {
		out = append(out, quota)
	}
	return out, nil
}

// instanceConditions returns the conditions of the license, of the rebuild and of the version.
func (s *Service) instanceConditions(ctx context.Context) ([]Notification, error) {
	status, err := s.sources.License.LicenseStatus(ctx)
	if err != nil {
		return nil, err
	}
	pending, capped, err := s.sources.Rebuild.PendingRebuild(ctx)
	if err != nil {
		return nil, err
	}
	version, err := s.sources.Version.Status(ctx)
	if err != nil {
		return nil, err
	}
	out := []Notification{}
	if n, ok := versionNotification(version); ok {
		out = append(out, n)
	}
	if n, ok := licenseNotification(licenseFacts{
		State: string(status.State), SubEndWarning: status.SubEndWarning, Pasted: status.LastRenewedAt == nil, Exp: status.Exp, SubEnd: status.SubEnd,
		Grace: license.GraceSeconds, Warning: license.SubEndWarningSeconds,
	}); ok {
		out = append(out, n)
	}
	if n, ok := rebuildNotification(instance.ProjectionTag, pending, capped, s.sources.ManualRebuild, time.Now()); ok {
		out = append(out, n)
	}
	return out, nil
}

// quotaCondition returns the condition of the month quota of an organization, ok false when there is none.
func (s *Service) quotaCondition(ctx context.Context, tenantID string) (Notification, bool, error) {
	u, err := s.sources.Usage.Usage(ctx, tenantID)
	if err != nil {
		return Notification{}, false, err
	}
	n, ok := quotaNotification(tenantID, quotaUsage{
		Spans: u.Spans, Quota: u.Quota, HardCap: u.HardCap, WarnAt: u.WarnAt, Metered: u.Metered,
		ResetsAt: u.ResetsAt.In(time.UTC),
	})
	return n, ok, nil
}
