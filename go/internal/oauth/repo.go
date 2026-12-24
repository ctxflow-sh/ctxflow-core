package oauth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
)

// errGone says that the row a lookup was after does not exist.
var errGone = errors.New("oauth: no such row")

func queries(tx db.Unscoped) *Queries { return New(db.Q(tx)) }

func clientByIDTx(ctx context.Context, tx db.Unscoped, id string) (GetClientRow, error) {
	row, err := queries(tx).GetClient(ctx, id)
	return lookup.Or(row, err, "find client", errGone)
}

func insertClientTx(ctx context.Context, tx db.Unscoped, p InsertClientParams) error {
	return db.Wrap(queries(tx).InsertClient(ctx, p), "insert client")
}

func updateClientDocumentTx(ctx context.Context, tx db.Unscoped, p UpdateClientFromDocumentParams) error {
	return db.Wrap(queries(tx).UpdateClientFromDocument(ctx, p), "update client")
}

func ensureResourceTx(ctx context.Context, tx db.Unscoped, id, identifier string) error {
	return db.Wrap(queries(tx).EnsureResource(ctx, EnsureResourceParams{ID: id, Identifier: identifier}), "ensure resource")
}

func linkClientResourceTx(ctx context.Context, tx db.Unscoped, id, clientID, resource string) error {
	return db.Wrap(queries(tx).LinkClientResource(ctx, LinkClientResourceParams{ID: id, ClientID: clientID, ResourceID: resource}), "link client resource")
}

func clientLinkedTx(ctx context.Context, tx db.Unscoped, clientID, resource string) (bool, error) {
	ok, err := queries(tx).ClientLinkedToResource(ctx, ClientLinkedToResourceParams{ClientID: clientID, ResourceID: resource})
	return ok, db.Wrap(err, "check client resource")
}

func countDynamicClientsTx(ctx context.Context, tx db.Unscoped, since, until time.Time) (int64, error) {
	n, err := queries(tx).CountDynamicClients(ctx, CountDynamicClientsParams{Since: &since, Until: &until})
	return n, db.Wrap(err, "count clients")
}

func consentOfTx(ctx context.Context, tx db.Unscoped, userID, clientID string, referenceID *string) (FindConsentRow, error) {
	row, err := queries(tx).FindConsent(ctx, FindConsentParams{UserID: &userID, ClientID: clientID, ReferenceID: referenceID})
	return lookup.Or(row, err, "find consent", errGone)
}

func insertConsentTx(ctx context.Context, tx db.Unscoped, p InsertConsentParams) error {
	return db.Wrap(queries(tx).InsertConsent(ctx, p), "insert consent")
}

func updateConsentTx(ctx context.Context, tx db.Unscoped, p UpdateConsentParams) error {
	return db.Wrap(queries(tx).UpdateConsent(ctx, p), "update consent")
}

// liveConsent is a consent that still stands, with what it covers.
type liveConsent = FindLiveConsentRow

func liveConsentTx(ctx context.Context, tx db.Unscoped, userID, clientID, organizationID string) (liveConsent, error) {
	row, err := queries(tx).FindLiveConsent(ctx, FindLiveConsentParams{UserID: &userID, ClientID: clientID, ReferenceID: &organizationID})
	return lookup.Or(row, err, "find live consent", errGone)
}

// lockLiveConsentTx is liveConsentTx holding the consent against a revocation until the transaction ends.
//
// The order of the locks is the one of whoever deletes grants, so neither can deadlock the other: first the rows a
// refresh token refers to (deleting a user, a membership or a client locks its row before the consent), then the
// consent, and only then refresh token rows.
func lockLiveConsentTx(ctx context.Context, tx db.Unscoped, userID, clientID, organizationID string) (liveConsent, error) {
	q := queries(tx)
	if _, err := q.LockUserKey(ctx, userID); err != nil {
		return lookup.Or(liveConsent{}, err, "lock user", errGone)
	}
	if _, err := q.LockOrganizationKey(ctx, organizationID); err != nil {
		return lookup.Or(liveConsent{}, err, "lock organization", errGone)
	}
	if _, err := q.LockClientKey(ctx, clientID); err != nil {
		return lookup.Or(liveConsent{}, err, "lock client", errGone)
	}
	row, err := q.LockLiveConsent(ctx, LockLiveConsentParams{UserID: &userID, ClientID: clientID, ReferenceID: &organizationID})
	return lookup.Or(liveConsent(row), err, "lock live consent", errGone)
}

// consentListing is a consent with its client and organization, for the connected apps screen.
type consentListing struct {
	ListConsentsRow
	LastUsed *time.Time
}

func listConsentsTx(ctx context.Context, tx db.Unscoped, userID string) ([]consentListing, error) {
	rows, err := queries(tx).ListConsents(ctx, &userID)
	if err != nil {
		return nil, fmt.Errorf("list consents: %w", err)
	}
	out := make([]consentListing, len(rows))
	for i, r := range rows {
		out[i] = consentListing{ListConsentsRow: r}
		if r.LastUsedAt.Valid {
			t := r.LastUsedAt.Time
			out[i].LastUsed = &t
		}
	}
	return out, nil
}

// deleteConsentWithTokensTx deletes a consent of the user and the refresh tokens of its grant; false when the user has none.
func deleteConsentWithTokensTx(ctx context.Context, tx db.Unscoped, userID, consentID string) (bool, error) {
	q := queries(tx)
	row, err := q.DeleteConsent(ctx, DeleteConsentParams{ID: consentID, UserID: &userID})
	if errors.Is(err, db.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("delete consent: %w", err)
	}
	err = q.DeleteRefreshOfGrant(ctx, DeleteRefreshOfGrantParams{UserID: userID, ClientID: row.ClientID, ReferenceID: row.ReferenceID})
	return true, db.Wrap(err, "delete grant tokens")
}

func refreshByHashTx(ctx context.Context, tx db.Unscoped, hash string) (FindRefreshRow, error) {
	row, err := queries(tx).FindRefresh(ctx, hash)
	return lookup.Or(row, err, "find refresh token", errGone)
}

func insertRefreshTx(ctx context.Context, tx db.Unscoped, p InsertRefreshParams) error {
	return db.Wrap(queries(tx).InsertRefresh(ctx, p), "insert refresh token")
}

func rotateRefreshTx(ctx context.Context, tx db.Unscoped, id string, now, replayUntil time.Time) (bool, error) {
	n, err := queries(tx).RotateRefresh(ctx, RotateRefreshParams{ID: id, Now: &now, ReplayUntil: &replayUntil})
	return n > 0, db.Wrap(err, "rotate refresh token")
}

func storeReplayTx(ctx context.Context, tx db.Unscoped, id, response string) error {
	return db.Wrap(queries(tx).StoreRefreshReplay(ctx, StoreRefreshReplayParams{ID: id, Response: &response}), "store replay")
}

func revokeRefreshTx(ctx context.Context, tx db.Unscoped, id string, now time.Time) (bool, error) {
	n, err := queries(tx).RevokeRefresh(ctx, RevokeRefreshParams{ID: id, Now: &now})
	return n > 0, db.Wrap(err, "revoke refresh token")
}

// deleteFamilyTx ends every refresh token of a client and user, and the access tokens linked to a refresh token.
func deleteFamilyTx(ctx context.Context, tx db.Unscoped, clientID, userID string) error {
	q := queries(tx)
	if err := q.DeleteAccessFamily(ctx, DeleteAccessFamilyParams{ClientID: clientID, UserID: &userID}); err != nil {
		return fmt.Errorf("delete access tokens: %w", err)
	}
	return db.Wrap(q.DeleteRefreshFamily(ctx, DeleteRefreshFamilyParams{ClientID: clientID, UserID: userID}), "delete refresh tokens")
}

// deleteTokensOfCodeTx deletes what an authorization code issued (RFC 6749 4.1.2).
func deleteTokensOfCodeTx(ctx context.Context, tx db.Unscoped, codeID string) error {
	q := queries(tx)
	if err := q.DeleteAccessOfCode(ctx, &codeID); err != nil {
		return fmt.Errorf("delete access tokens: %w", err)
	}
	return db.Wrap(q.DeleteRefreshOfCode(ctx, &codeID), "delete refresh tokens")
}

func insertVerificationTx(ctx context.Context, tx db.Unscoped, p InsertVerificationParams) error {
	return db.Wrap(queries(tx).InsertVerification(ctx, p), "insert code")
}

func verificationByIdentifierTx(ctx context.Context, tx db.Unscoped, identifier string) (FindVerificationRow, error) {
	row, err := queries(tx).FindVerification(ctx, identifier)
	return lookup.Or(row, err, "find code", errGone)
}

// claimVerificationTx deletes the row; false when it was already gone.
func claimVerificationTx(ctx context.Context, tx db.Unscoped, identifier string) (bool, error) {
	_, err := queries(tx).ClaimVerification(ctx, identifier)
	if errors.Is(err, db.ErrNoRows) {
		return false, nil
	}
	return err == nil, db.Wrap(err, "claim code")
}

func sessionActiveTx(ctx context.Context, tx db.Unscoped, id string) (bool, error) {
	_, err := queries(tx).ActiveSession(ctx, id)
	if errors.Is(err, db.ErrNoRows) {
		return false, nil
	}
	return err == nil, db.Wrap(err, "find session")
}

func userPresentTx(ctx context.Context, tx db.Unscoped, id string) (bool, error) {
	ok, err := queries(tx).UserExists(ctx, id)
	return ok, db.Wrap(err, "find user")
}

func listKeysTx(ctx context.Context, tx db.Unscoped) ([]ListKeysRow, error) {
	rows, err := queries(tx).ListKeys(ctx)
	return rows, db.Wrap(err, "list keys")
}

func insertKeyTx(ctx context.Context, tx db.Unscoped, p InsertKeyParams) error {
	return db.Wrap(queries(tx).InsertKey(ctx, p), "insert key")
}

func membershipOfTx(ctx context.Context, tx db.Unscoped, userID, organizationID string) (FindMembershipRow, error) {
	row, err := queries(tx).FindMembership(ctx, FindMembershipParams{UserID: userID, OrganizationID: organizationID})
	return lookup.Or(row, err, "find membership", errGone)
}

func countLiveOrganizationsTx(ctx context.Context, tx db.Unscoped, userID string) (int64, error) {
	n, err := queries(tx).CountLiveOrganizations(ctx, userID)
	return n, db.Wrap(err, "count organizations")
}

func liveMembershipsTx(ctx context.Context, tx db.Unscoped, userID string) ([]ListLiveMembershipsRow, error) {
	rows, err := queries(tx).ListLiveMemberships(ctx, userID)
	return rows, db.Wrap(err, "list memberships")
}

// sweepBatch is what one batch of the sweep deleted.
type sweepBatch struct{ verifications, refresh, access, assertions, clients int64 }

func sweepOnceTx(ctx context.Context, tx db.Unscoped, now, refreshCutoff, idleCutoff time.Time, batch int32) (sweepBatch, error) {
	q := queries(tx)
	var out sweepBatch
	var err error
	if out.verifications, err = q.SweepVerifications(ctx, SweepVerificationsParams{Now: now, Batch: batch}); err != nil {
		return out, fmt.Errorf("sweep codes: %w", err)
	}
	if out.refresh, err = q.SweepRefresh(ctx, SweepRefreshParams{Cutoff: refreshCutoff, Batch: batch}); err != nil {
		return out, fmt.Errorf("sweep refresh tokens: %w", err)
	}
	if out.access, err = q.SweepAccess(ctx, SweepAccessParams{Now: now, Batch: batch}); err != nil {
		return out, fmt.Errorf("sweep access tokens: %w", err)
	}
	if out.assertions, err = q.SweepAssertions(ctx, SweepAssertionsParams{Now: now, Batch: batch}); err != nil {
		return out, fmt.Errorf("sweep assertions: %w", err)
	}
	if out.clients, err = q.SweepIdleClients(ctx, SweepIdleClientsParams{Cutoff: &idleCutoff, Batch: batch}); err != nil {
		return out, fmt.Errorf("sweep clients: %w", err)
	}
	return out, nil
}

// insertAssertionTx records a client assertion id; false when it was already recorded (a replay).
func insertAssertionTx(ctx context.Context, tx db.Unscoped, id string, expires time.Time) (bool, error) {
	n, err := queries(tx).InsertAssertion(ctx, InsertAssertionParams{ID: id, ExpiresAt: expires})
	return n == 1, db.Wrap(err, "insert assertion")
}

func upsertBuiltinClientTx(ctx context.Context, tx db.Unscoped, p UpsertBuiltinClientParams) error {
	return db.Wrap(queries(tx).UpsertBuiltinClient(ctx, p), "store built-in client")
}

func insertCLIClientTx(ctx context.Context, tx db.Unscoped, p InsertCLIClientParams) error {
	return db.Wrap(queries(tx).InsertCLIClient(ctx, p), "insert client")
}

func listAdminClientsTx(ctx context.Context, tx db.Unscoped) ([]ListAdminClientsRow, error) {
	rows, err := queries(tx).ListAdminClients(ctx)
	return rows, db.Wrap(err, "list clients")
}

func setClientDisabledTx(ctx context.Context, tx db.Unscoped, clientID string, disabled bool) (bool, error) {
	n, err := queries(tx).SetClientDisabled(ctx, SetClientDisabledParams{ClientID: clientID, Disabled: &disabled})
	return n > 0, db.Wrap(err, "disable client")
}

func deleteClientTx(ctx context.Context, tx db.Unscoped, clientID string) (bool, error) {
	n, err := queries(tx).DeleteClient(ctx, clientID)
	return n > 0, db.Wrap(err, "delete client")
}
