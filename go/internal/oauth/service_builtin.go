package oauth

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
)

// The built-in client is the command line client of ctxflow: public (PKCE, no secret), on a loopback redirect of any
// port, and the only client with the scope and the resource of the API. Its id is public, so any program on the
// computer of a user can present it: that is why a request for the API is approved every time.
const (
	BuiltinClientID    = "ctxflow-cli"
	builtinName        = "ctxflow CLI"
	builtinRedirectURI = "http://127.0.0.1/callback"
)

// Prepare stores what the server needs before its first request: the two protected resources and the built-in client.
// It may run again, and on several replicas at once. It restores the definition of the built-in client (a removed one
// is created again) and never changes whether it is disabled.
func (s *Service) Prepare(ctx context.Context) error {
	ids := make([]string, 4)
	for i := range ids {
		id, err := randx.String(32, randx.Alphanumeric)
		if err != nil {
			return err
		}
		ids[i] = id
	}
	method, appType, name := "none", "native", builtinName
	return s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		if err := ensureResourceTx(ctx, tx, ids[0], s.id.MCPResource); err != nil {
			return err
		}
		if err := ensureResourceTx(ctx, tx, ids[1], s.id.APIResource); err != nil {
			return err
		}
		if err := upsertBuiltinClientTx(ctx, tx, UpsertBuiltinClientParams{
			ID: ids[2], ClientID: BuiltinClientID, Name: &name, RedirectUris: []string{builtinRedirectURI},
			GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"},
			TokenEndpointAuthMethod: &method, ApplicationType: &appType, Scopes: []string{ScopeAPI, ScopeOffline},
		}); err != nil {
			return err
		}
		return linkClientResourceTx(ctx, tx, ids[3], BuiltinClientID, s.id.APIResource)
	})
}
