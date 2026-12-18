package oauth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// errGone says that the row a lookup was after does not exist.
var errGone = errors.New("oauth: no such row")

func found[T any](v T, err error, what string) (T, error) {
	if errors.Is(err, db.ErrNoRows) {
		return v, errGone
	}
	if err != nil {
		return v, fmt.Errorf("%s: %w", what, err)
	}
	return v, nil
}

func wrap(err error, what string) error {
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

func queries(tx db.Unscoped) *Queries { return New(db.Q(tx)) }

func clientByIDTx(ctx context.Context, tx db.Unscoped, id string) (GetClientRow, error) {
	row, err := queries(tx).GetClient(ctx, id)
	return found(row, err, "find client")
}

func insertClientTx(ctx context.Context, tx db.Unscoped, p InsertClientParams) error {
	return wrap(queries(tx).InsertClient(ctx, p), "insert client")
}

func updateClientDocumentTx(ctx context.Context, tx db.Unscoped, p UpdateClientFromDocumentParams) error {
	return wrap(queries(tx).UpdateClientFromDocument(ctx, p), "update client")
}

func ensureResourceTx(ctx context.Context, tx db.Unscoped, id, identifier string) error {
	return wrap(queries(tx).EnsureResource(ctx, EnsureResourceParams{ID: id, Identifier: identifier}), "ensure resource")
}

func linkClientResourceTx(ctx context.Context, tx db.Unscoped, id, clientID, resource string) error {
	return wrap(queries(tx).LinkClientResource(ctx, LinkClientResourceParams{ID: id, ClientID: clientID, ResourceID: resource}), "link client resource")
}

func clientLinkedTx(ctx context.Context, tx db.Unscoped, clientID, resource string) (bool, error) {
	ok, err := queries(tx).ClientLinkedToResource(ctx, ClientLinkedToResourceParams{ClientID: clientID, ResourceID: resource})
	return ok, wrap(err, "check client resource")
}

func countDynamicClientsTx(ctx context.Context, tx db.Unscoped, since *time.Time) (int64, error) {
	var arg pgtype.Timestamptz
	if since != nil {
		arg = pgtype.Timestamptz{Time: *since, Valid: true}
	}
	n, err := queries(tx).CountDynamicClients(ctx, arg)
	return n, wrap(err, "count clients")
}

func consentOfTx(ctx context.Context, tx db.Unscoped, userID, clientID string, referenceID *string) (FindConsentRow, error) {
	row, err := queries(tx).FindConsent(ctx, FindConsentParams{UserID: &userID, ClientID: clientID, ReferenceID: referenceID})
	return found(row, err, "find consent")
}

func insertConsentTx(ctx context.Context, tx db.Unscoped, p InsertConsentParams) error {
	return wrap(queries(tx).InsertConsent(ctx, p), "insert consent")
}

func updateConsentTx(ctx context.Context, tx db.Unscoped, p UpdateConsentParams) error {
	return wrap(queries(tx).UpdateConsent(ctx, p), "update consent")
}

func liveConsentScopesTx(ctx context.Context, tx db.Unscoped, userID, clientID, organizationID string) ([]string, error) {
	scopes, err := queries(tx).FindLiveConsentScopes(ctx, FindLiveConsentScopesParams{UserID: &userID, ClientID: clientID, ReferenceID: &organizationID})
	return found(scopes, err, "find live consent")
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
	return true, wrap(err, "delete grant tokens")
}

func deleteOrganizationGrantsTx(ctx context.Context, tx db.Unscoped, userID, organizationID string) error {
	q := queries(tx)
	if err := q.DeleteOrganizationConsents(ctx, DeleteOrganizationConsentsParams{UserID: &userID, OrganizationID: &organizationID}); err != nil {
		return fmt.Errorf("delete consents: %w", err)
	}
	if err := q.DeleteOrganizationRefresh(ctx, DeleteOrganizationRefreshParams{UserID: userID, OrganizationID: &organizationID}); err != nil {
		return fmt.Errorf("delete refresh tokens: %w", err)
	}
	return wrap(q.DeleteOrganizationAccess(ctx, DeleteOrganizationAccessParams{UserID: &userID, OrganizationID: &organizationID}), "delete access tokens")
}

func refreshByHashTx(ctx context.Context, tx db.Unscoped, hash string) (FindRefreshRow, error) {
	row, err := queries(tx).FindRefresh(ctx, hash)
	return found(row, err, "find refresh token")
}

func insertRefreshTx(ctx context.Context, tx db.Unscoped, p InsertRefreshParams) error {
	return wrap(queries(tx).InsertRefresh(ctx, p), "insert refresh token")
}

func rotateRefreshTx(ctx context.Context, tx db.Unscoped, id string, now, replayUntil time.Time) (bool, error) {
	n, err := queries(tx).RotateRefresh(ctx, RotateRefreshParams{ID: id, Now: &now, ReplayUntil: &replayUntil})
	return n > 0, wrap(err, "rotate refresh token")
}

func storeReplayTx(ctx context.Context, tx db.Unscoped, id, response string) error {
	return wrap(queries(tx).StoreRefreshReplay(ctx, StoreRefreshReplayParams{ID: id, Response: &response}), "store replay")
}

func revokeRefreshTx(ctx context.Context, tx db.Unscoped, id string, now time.Time) (bool, error) {
	n, err := queries(tx).RevokeRefresh(ctx, RevokeRefreshParams{ID: id, Now: &now})
	return n > 0, wrap(err, "revoke refresh token")
}

// deleteFamilyTx ends every refresh token of a client and user, and the access tokens linked to a refresh token.
func deleteFamilyTx(ctx context.Context, tx db.Unscoped, clientID, userID string) error {
	q := queries(tx)
	if err := q.DeleteAccessFamily(ctx, DeleteAccessFamilyParams{ClientID: clientID, UserID: &userID}); err != nil {
		return fmt.Errorf("delete access tokens: %w", err)
	}
	return wrap(q.DeleteRefreshFamily(ctx, DeleteRefreshFamilyParams{ClientID: clientID, UserID: userID}), "delete refresh tokens")
}

// deleteTokensOfCodeTx deletes what an authorization code issued (RFC 6749 4.1.2).
func deleteTokensOfCodeTx(ctx context.Context, tx db.Unscoped, codeID string) error {
	q := queries(tx)
	if err := q.DeleteAccessOfCode(ctx, &codeID); err != nil {
		return fmt.Errorf("delete access tokens: %w", err)
	}
	return wrap(q.DeleteRefreshOfCode(ctx, &codeID), "delete refresh tokens")
}

func insertVerificationTx(ctx context.Context, tx db.Unscoped, p InsertVerificationParams) error {
	return wrap(queries(tx).InsertVerification(ctx, p), "insert code")
}

func verificationByIdentifierTx(ctx context.Context, tx db.Unscoped, identifier string) (FindVerificationRow, error) {
	row, err := queries(tx).FindVerification(ctx, identifier)
	return found(row, err, "find code")
}

// claimVerificationTx deletes the row; false when it was already gone.
func claimVerificationTx(ctx context.Context, tx db.Unscoped, identifier string) (bool, error) {
	_, err := queries(tx).ClaimVerification(ctx, identifier)
	if errors.Is(err, db.ErrNoRows) {
		return false, nil
	}
	return err == nil, wrap(err, "claim code")
}

func sessionActiveTx(ctx context.Context, tx db.Unscoped, id string) (bool, error) {
	_, err := queries(tx).ActiveSession(ctx, id)
	if errors.Is(err, db.ErrNoRows) {
		return false, nil
	}
	return err == nil, wrap(err, "find session")
}

func userPresentTx(ctx context.Context, tx db.Unscoped, id string) (bool, error) {
	ok, err := queries(tx).UserExists(ctx, id)
	return ok, wrap(err, "find user")
}

func listKeysTx(ctx context.Context, tx db.Unscoped) ([]ListKeysRow, error) {
	rows, err := queries(tx).ListKeys(ctx)
	return rows, wrap(err, "list keys")
}

func insertKeyTx(ctx context.Context, tx db.Unscoped, p InsertKeyParams) error {
	return wrap(queries(tx).InsertKey(ctx, p), "insert key")
}

func membershipOfTx(ctx context.Context, tx db.Unscoped, userID, organizationID string) (FindMembershipRow, error) {
	row, err := queries(tx).FindMembership(ctx, FindMembershipParams{UserID: userID, OrganizationID: organizationID})
	return found(row, err, "find membership")
}

func countLiveOrganizationsTx(ctx context.Context, tx db.Unscoped, userID string) (int64, error) {
	n, err := queries(tx).CountLiveOrganizations(ctx, userID)
	return n, wrap(err, "count organizations")
}

func liveMembershipsTx(ctx context.Context, tx db.Unscoped, userID string) ([]ListLiveMembershipsRow, error) {
	rows, err := queries(tx).ListLiveMemberships(ctx, userID)
	return rows, wrap(err, "list memberships")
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
