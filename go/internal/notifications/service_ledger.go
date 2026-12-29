package notifications

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// VerificationFailed records the event of a verification that found a chain broken, in the transaction that ends the
// verification. It is for the user who started it, or for every member of the organization when none did (a key).
// Failures of one environment join while the event lives. It implements ledger.FailureRecorder.
func (s *Service) VerificationFailed(ctx context.Context, tx db.TenantTx, f ledger.FailedVerification) error {
	if f.UserID != "" {
		// The account may be gone since it started the verification: then there is nobody to tell.
		found, err := accountExists(ctx, tx, f.UserID)
		if err != nil || !found {
			return err
		}
	}
	project, environment, err := environmentNames(ctx, tx, f.Environment)
	if err != nil {
		return err
	}
	_, err = s.Record(ctx, tx, Notice{
		Kind: KindLedgerVerifyFailed,
		Scope: Scope{
			TenantID: f.Environment.TenantID, ProjectID: f.Environment.ProjectID,
			EnvironmentID: f.Environment.EnvironmentID, UserID: f.UserID,
		},
		DedupKey:    f.Environment.EnvironmentID,
		Title:       "Ledger verification failed",
		Body:        verificationFailedText(project, environment, f.Seq, f.Reason),
		Link:        "/projects/" + f.Environment.ProjectID + "/environments/" + f.Environment.EnvironmentID + "/ledger",
		ActionLabel: "Open ledger",
	})
	return err
}
