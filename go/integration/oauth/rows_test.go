//go:build integration

package oauth

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// consentRow is a row of oauth_consent.
type consentRow struct {
	ID          string    `db:"id"`
	ReferenceID *string   `db:"reference_id"`
	Scopes      []string  `db:"scopes"`
	Resources   []string  `db:"resources"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
}

func consentRows(t *testing.T, userID, clientID string) []consentRow {
	t.Helper()
	return harness.Rows[consentRow](t, `select id, reference_id, scopes, resources, created_at, updated_at from oauth_consent
		where user_id = $1 and client_id = $2 order by reference_id`, userID, clientID)
}

// refreshRow is a row of oauth_refresh_token.
type refreshRow struct {
	ID                      string     `db:"id"`
	ReferenceID             *string    `db:"reference_id"`
	Scopes                  []string   `db:"scopes"`
	Resources               []string   `db:"resources"`
	AuthorizationCodeID     *string    `db:"authorization_code_id"`
	Revoked                 *time.Time `db:"revoked"`
	RotatedAt               *time.Time `db:"rotated_at"`
	RotationReplayExpiresAt *time.Time `db:"rotation_replay_expires_at"`
	ExpiresAt               time.Time  `db:"expires_at"`
	CreatedAt               time.Time  `db:"created_at"`
}

func refreshRows(t *testing.T, userID, clientID string) []refreshRow {
	t.Helper()
	return harness.Rows[refreshRow](t, `select id, reference_id, scopes, resources, authorization_code_id, revoked, rotated_at,
		rotation_replay_expires_at, expires_at, created_at from oauth_refresh_token where user_id = $1 and client_id = $2
		order by created_at`, userID, clientID)
}

// inOrganization keeps the refresh rows of one organization.
func inOrganization(rows []refreshRow, tenantID string) []refreshRow {
	var out []refreshRow
	for _, r := range rows {
		if r.ReferenceID != nil && *r.ReferenceID == tenantID {
			out = append(out, r)
		}
	}
	return out
}

// referenceIDs lists the organization of each row, from its reference_id.
func referenceIDs[T any](t *testing.T, rows []T, reference func(T) *string) []string {
	t.Helper()
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = harness.Deref(t, reference(r), "reference_id")
	}
	return out
}

func consentReference(r consentRow) *string { return r.ReferenceID }
func refreshReference(r refreshRow) *string { return r.ReferenceID }

// codeRows counts the verification rows (authorization codes) whose payload names the user and the client.
func codeRows(t *testing.T, userID, clientID string) int {
	t.Helper()
	return harness.One[int](t, `select count(*)::int from verification where value like $1 and value like $2`, "%"+userID+"%", "%"+clientID+"%")
}

// oauthDigest is one digest of the consents and refresh tokens of a client, to show that a refused call changed none.
// For one user (userID not empty) it covers that user's rows only; otherwise it covers the client row too.
func oauthDigest(t *testing.T, clientID, userID string) string {
	t.Helper()
	docs := harness.Rows[string](t, `select doc from (
		select to_jsonb(c)::text as doc from oauth_consent c where client_id = $1 and ($2 = '' or user_id = $2)
		union all select to_jsonb(r)::text from oauth_refresh_token r where client_id = $1 and ($2 = '' or user_id = $2)
		union all select to_jsonb(k)::text from oauth_client k where client_id = $1 and $2 = ''
	) q order by doc`, clientID, userID)
	sum := sha256.Sum256([]byte(strings.Join(docs, "\n")))
	return hex.EncodeToString(sum[:])
}

// clientExists reports whether the oauth_client row exists.
func clientExists(t *testing.T, clientID string) bool {
	t.Helper()
	return len(harness.Rows[int](t, `select 1 from oauth_client where client_id = $1`, clientID)) > 0
}
