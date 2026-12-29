package oauth

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
)

// AdminClient is a client as the command line lists it.
type AdminClient struct {
	ClientID string
	Origin   Origin
	Disabled bool
	Name     string
}

// AdminNewClient is what `oauth-client add` registers.
type AdminNewClient struct {
	Name         string
	RedirectURIs []string
	// Confidential also creates a client secret, returned once.
	Confidential bool
}

// AddAdminClient registers a client by the administrator: PKCE required, authorization code and refresh grants, linked
// to the MCP resource, marked as registered by the CLI. It returns the client id and, for a confidential client, its
// secret (stored hashed, so this is the only time it can be shown).
func (s *Service) AddAdminClient(ctx context.Context, in AdminNewClient) (clientID string, secret *string, err error) {
	clientID = uuid.NewString()
	rowID := uuid.NewString()
	linkID, resourceID, err := twoIDs()
	if err != nil {
		return "", nil, err
	}
	method, appType := "none", "native"
	var hashed *string
	if in.Confidential {
		plain, err := randx.String(43, randx.Alphanumeric+"-_")
		if err != nil {
			return "", nil, err
		}
		secret = &plain
		h := secretbox.SHA256Base64(plain)
		hashed = &h
		method = "client_secret_basic"
	}
	if allHTTPS(in.RedirectURIs) {
		appType = "web"
	}
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		err := insertCLIClientTx(ctx, tx, InsertCLIClientParams{
			ID: rowID, ClientID: clientID, ClientSecret: hashed, Name: &in.Name, RedirectUris: in.RedirectURIs,
			GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"},
			TokenEndpointAuthMethod: &method, ApplicationType: &appType, Scopes: []string{ScopeMCP, ScopeOffline},
		})
		if err != nil {
			return err
		}
		// The resource exists once a server started; a fresh database gets it here.
		if err := ensureResourceTx(ctx, tx, resourceID, s.id.MCPResource); err != nil {
			return err
		}
		return linkClientResourceTx(ctx, tx, linkID, clientID, s.id.MCPResource)
	})
	if err != nil {
		return "", nil, err
	}
	return clientID, secret, nil
}

// allHTTPS reports whether every URI is an https one.
func allHTTPS(uris []string) bool {
	for _, u := range uris {
		if !strings.HasPrefix(u, "https:") {
			return false
		}
	}
	return true
}

// ListAdminClients lists every client, oldest first.
func (s *Service) ListAdminClients(ctx context.Context) ([]AdminClient, error) {
	var out []AdminClient
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		rows, err := listAdminClientsTx(ctx, tx)
		for _, r := range rows {
			out = append(out, AdminClient{ClientID: r.ClientID, Origin: OriginOf(r.ClientDiscoveryID, r.Metadata), Disabled: r.Disabled, Name: ptrx.Or(r.Name)})
		}
		return err
	})
	return out, err
}

// DisableAdminClient stops a client from authorizing or refreshing; false when there is no such client.
func (s *Service) DisableAdminClient(ctx context.Context, clientID string) (found bool, err error) {
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
		found, err = setClientDisabledTx(ctx, tx, clientID, true)
		return err
	})
	return found, err
}

// RemoveAdminClient deletes a client with its consents and tokens; false when there is no such client.
func (s *Service) RemoveAdminClient(ctx context.Context, clientID string) (found bool, err error) {
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
		found, err = deleteClientTx(ctx, tx, clientID)
		return err
	})
	return found, err
}
