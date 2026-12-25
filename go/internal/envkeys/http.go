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
	listOutput    struct{ Body []KeyBody }
	keyOutput     struct{ Body KeyBody }
	createdOutput struct{ Body CreatedKeyBody }
	createInput   struct {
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

func operation(id, method, path, summary, description string, errs ...apierr.Code) api.Operation {
	return api.Operation{
		ID: id, Method: method, Path: path, Tags: []string{"API keys"}, Summary: summary, Description: description,
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: false}, Errors: errs,
	}
}

// Register declares the operations of the environment keys on a.
func Register(a *api.API, s *Service) {
	api.Register(a, operation("listApiKeys", http.MethodGet, keysPath, "API keys of an environment, newest first",
		"Never includes the hash.", apierr.NotFound).
		Columns("id", "name", "prefix", "createdAt", "lastUsedAt", "revokedAt", "lastRejectionReason"),
		guard.Can("apiKey", "read"), func(ctx context.Context, t guard.Tenant, in *environmentPath) (*listOutput, error) {
			keys, err := s.List(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID)
			if err != nil {
				return nil, err
			}
			out := make([]KeyBody, len(keys))
			for i, k := range keys {
				out[i] = toKeyBody(k)
			}
			return &listOutput{Body: out}, nil
		})
	api.Register(a, operation("createApiKey", http.MethodPost, keysPath, "Creates an API key",
		"The full secret is in this response only; just its hash is stored.", apierr.NotFound),
		guard.Can("apiKey", "create"), func(ctx context.Context, t guard.Tenant, in *createInput) (*createdOutput, error) {
			c, err := s.Create(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, in.Body.Name)
			if err != nil {
				return nil, err
			}
			return &createdOutput{Body: toCreatedBody(c)}, nil
		})
	api.Register(a, operation("revokeApiKey", http.MethodPost, keysPath+"/{keyId}/revoke", "Revokes an API key",
		"Revoked keys stop resolving at once. When the key was the replacement of a rotation, the old key is unlinked and can be rotated again.",
		apierr.NotFound).AsDestructive(),
		guard.Can("apiKey", "revoke"), func(ctx context.Context, t guard.Tenant, in *keyPath) (*keyOutput, error) {
			k, err := s.Revoke(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, in.KeyID)
			if err != nil {
				return nil, err
			}
			return &keyOutput{Body: toKeyBody(k)}, nil
		})
	api.Register(a, operation("rotateApiKey", http.MethodPost, keysPath+"/{keyId}/rotate", "Rotates an API key",
		"Creates a new key in the same environment and links the old one to it; the old key keeps working until it is revoked. "+
			"The full secret of the new key is in this response only. A revoked or already replaced key is a CONFLICT; "+
			"a key of another environment is NOT_FOUND.", apierr.NotFound, apierr.Conflict),
		guard.Can("apiKey", "create"), func(ctx context.Context, t guard.Tenant, in *rotateInput) (*createdOutput, error) {
			c, err := s.Rotate(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, in.KeyID, in.Body.Name)
			if err != nil {
				return nil, err
			}
			return &createdOutput{Body: toCreatedBody(c)}, nil
		})
}
