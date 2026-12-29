package envkeys

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// KeyBody is an API key as listed: never the hash or the secret.
type KeyBody struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Prefix    string `json:"prefix"`
	CreatedAt string `json:"createdAt" format:"date-time"`
	// LastUsedAt is the last accepted request, null before the first.
	LastUsedAt *string `json:"lastUsedAt" format:"date-time" nullable:"true"`
	RevokedAt  *string `json:"revokedAt" format:"date-time" nullable:"true"`
	// LastRejectedAt is the last 401 of the ingest attributed to the key, and LastRejectionReason why; null when none.
	LastRejectedAt      *string `json:"lastRejectedAt" format:"date-time" nullable:"true"`
	LastRejectionReason *string `json:"lastRejectionReason" enum:"revoked,wrong_secret" nullable:"true"`
	// ReplacedByID is the id of the key that replaced this one in a rotation; null when it was never rotated.
	ReplacedByID *string `json:"replacedById" nullable:"true"`
}

// CreatedKeyBody is the answer of the create route: the only time the full secret is returned.
type CreatedKeyBody struct {
	KeyBody
	Secret string `json:"secret"`
}

// NameBody is the body of the create and rotate routes: the name of the new key.
type NameBody struct {
	Name string `json:"name" doc:"Name of the new key, 1 to 80 characters after trimming."`
}

func toKeyBody(k Key) KeyBody {
	return KeyBody{
		ID: k.ID, Name: k.Name, Prefix: k.Prefix, CreatedAt: wire.ISO(k.CreatedAt), LastUsedAt: wire.ISOPtr(k.LastUsedAt),
		RevokedAt: wire.ISOPtr(k.RevokedAt), LastRejectedAt: wire.ISOPtr(k.LastRejectedAt),
		LastRejectionReason: knownReason(k.LastRejectionReason), ReplacedByID: k.ReplacedByID,
	}
}

// knownReason is the stored reason when it is a known one (a CHECK constraint keeps the column to them).
func knownReason(stored *string) *string {
	if stored != nil && (*stored == "revoked" || *stored == "wrong_secret") {
		return stored
	}
	return nil
}

func toCreatedBody(c Created) CreatedKeyBody {
	return CreatedKeyBody{KeyBody: toKeyBody(c.Key), Secret: c.Secret}
}

type environmentPath struct {
	ProjectID     string `path:"projectId" minLength:"1"`
	EnvironmentID string `path:"environmentId" minLength:"1"`
}

type (
	createInput struct {
		ProjectID     string `path:"projectId" minLength:"1"`
		EnvironmentID string `path:"environmentId" minLength:"1"`
		Body          NameBody
	}
	keyPath struct {
		ProjectID     string `path:"projectId" minLength:"1"`
		EnvironmentID string `path:"environmentId" minLength:"1"`
		KeyID         string `path:"keyId" minLength:"1" doc:"The key: an id from listApiKeys."`
	}
	rotateInput struct {
		ProjectID     string `path:"projectId" minLength:"1"`
		EnvironmentID string `path:"environmentId" minLength:"1"`
		KeyID         string `path:"keyId" minLength:"1" doc:"The key: an id from listApiKeys."`
		Body          NameBody
	}
)

const keysPath = "/projects/{projectId}/environments/{environmentId}/api-keys"

var operation = api.ProjectOperations("API keys")

// Register declares the operations of the environment keys on a.
func Register(a *api.API, s *Service) {
	list := func(ctx context.Context, c tenant.Context, in *environmentPath) ([]Key, error) {
		return s.List(ctx, c, in.ProjectID, in.EnvironmentID)
	}
	api.Register(a, operation("listApiKeys", http.MethodGet, keysPath, "API keys of an environment, newest first",
		"Never includes the hash.", apierr.NotFound).
		Columns("id", "name", "prefix", "createdAt", "lastUsedAt", "revokedAt", "lastRejectionReason"),
		guard.Can("apiKey", "read"), api.RespondList(list, toKeyBody))
	add := func(ctx context.Context, c tenant.Context, in *createInput) (Created, error) {
		return s.Create(ctx, c, in.ProjectID, in.EnvironmentID, in.Body.Name)
	}
	api.Register(a, operation("createApiKey", http.MethodPost, keysPath, "Creates an API key",
		"The full secret is in this response only; just its hash is stored.", apierr.NotFound),
		guard.Can("apiKey", "create"), api.Respond(add, toCreatedBody))
	revoke := func(ctx context.Context, c tenant.Context, in *keyPath) (Key, error) {
		return s.Revoke(ctx, c, in.ProjectID, in.EnvironmentID, in.KeyID)
	}
	api.Register(a, operation("revokeApiKey", http.MethodPost, keysPath+"/{keyId}/revoke", "Revokes an API key",
		"Revoked keys stop resolving at once. When the key was the replacement of a rotation, the old key is unlinked and can be rotated again.",
		apierr.NotFound).AsDestructive(),
		guard.Can("apiKey", "revoke"), api.Respond(revoke, toKeyBody))
	rotate := func(ctx context.Context, c tenant.Context, in *rotateInput) (Created, error) {
		return s.Rotate(ctx, c, in.ProjectID, in.EnvironmentID, in.KeyID, in.Body.Name)
	}
	api.Register(a, operation("rotateApiKey", http.MethodPost, keysPath+"/{keyId}/rotate", "Rotates an API key",
		"Creates a new key in the same environment and links the old one to it; the old key keeps working until it is revoked. "+
			"The full secret of the new key is in this response only. A revoked or already replaced key is a CONFLICT; "+
			"a key of another environment is NOT_FOUND.", apierr.NotFound, apierr.Conflict),
		guard.Can("apiKey", "create"), api.Respond(rotate, toCreatedBody))
}
