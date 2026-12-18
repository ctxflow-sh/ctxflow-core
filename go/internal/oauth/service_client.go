package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// clientInsert turns a client to store into the parameters of its row.
func clientInsert(id, clientID string, discovery *string, c NewClient, now time.Time) InsertClientParams {
	return InsertClientParams{
		ID: id, ClientID: clientID, ClientDiscoveryID: discovery, Name: c.Name, Uri: c.URI, Icon: c.Icon, Contacts: c.Contacts,
		Tos: c.TOS, Policy: c.Policy, SoftwareID: c.SoftwareID, SoftwareVersion: c.SoftwareVersion, RedirectUris: c.RedirectURIs,
		TokenEndpointAuthMethod: &c.AuthMethod, ApplicationType: c.AppType, GrantTypes: c.GrantTypes, ResponseTypes: c.ResponseTypes,
		Scopes: c.Scopes, Now: &now,
	}
}

// RegisterClient registers a public client (RFC 7591) after the limits of LimitDynamicRegistration and the room check
// (counted in the database, so it holds on every instance). It returns the body of the 201 response.
func (s *Service) RegisterClient(ctx context.Context, body map[string]any) (map[string]any, error) {
	c, refusal := LimitDynamicRegistration(body, s.cfg.DCRRedirectHosts)
	if refusal != nil {
		return nil, refusal
	}
	now := s.now()
	var room bool
	if err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		recent, err := countDynamicClientsTx(ctx, tx, ptr(now.Add(-time.Hour)))
		if err != nil {
			return err
		}
		total, err := countDynamicClientsTx(ctx, tx, nil)
		room = recent < DCRMaxPerHour && total < DCRMaxClients
		return err
	}); err != nil {
		return nil, err
	}
	if !room {
		return nil, &Refusal{Status: 429, Code: "temporarily_unavailable", Description: "too many clients registered recently, try again later"}
	}
	clientID, err := Random(32, Letters)
	if err != nil {
		return nil, err
	}
	rowID, err := Random(32, Alphanumeric)
	if err != nil {
		return nil, err
	}
	linkID, err := Random(32, Alphanumeric)
	if err != nil {
		return nil, err
	}
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		if err := insertClientTx(ctx, tx, clientInsert(rowID, clientID, nil, c, now)); err != nil {
			return err
		}
		return linkClientResourceTx(ctx, tx, linkID, clientID, s.id.MCPResource)
	})
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"client_id": clientID, "client_id_issued_at": now.Unix(), "redirect_uris": c.RedirectURIs, "grant_types": c.GrantTypes,
		"response_types": c.ResponseTypes, "token_endpoint_auth_method": "none", "scope": strings.Join(c.Scopes, " "),
		"application_type": *c.AppType,
	}
	for k, v := range map[string]*string{"client_name": c.Name, "client_uri": c.URI, "logo_uri": c.Icon, "tos_uri": c.TOS,
		"policy_uri": c.Policy, "software_id": c.SoftwareID, "software_version": c.SoftwareVersion} {
		if v != nil {
			out[k] = *v
		}
	}
	if len(c.Contacts) > 0 {
		out["contacts"] = c.Contacts
	}
	return out, nil
}

func ptr[T any](v T) *T { return &v }

// document reads the metadata document of a client: the one a test registered, or the one the fetcher reads.
func (s *Service) document(ctx context.Context, clientID string) ([]byte, error) {
	if v, ok := s.docs.Load(clientID); ok {
		if b, ok := v.([]byte); ok {
			return b, nil
		}
	}
	if s.fetch == nil {
		return nil, errors.New("no transport")
	}
	body, _, err := s.fetch(ctx, clientID)
	return body, err
}

func (s *Service) cimdAllowed(raw string) bool {
	u, ok := CIMDClientURL(raw)
	return ok && s.cfg.CIMD && (len(s.cfg.CIMDHosts) == 0 || slices.Contains(s.cfg.CIMDHosts, u.Hostname()))
}

// fetchDocument reads and validates the document of a client id.
func (s *Service) fetchDocument(ctx context.Context, clientID string) (CIMDDocument, error) {
	body, err := s.document(ctx, clientID)
	if err != nil {
		return CIMDDocument{}, fmt.Errorf("the metadata document cannot be read: %w", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return CIMDDocument{}, errors.New("the metadata document is not a JSON object")
	}
	return ParseCIMDDocument(clientID, doc)
}

// clientFor returns the client of an authorization request. A client id that is an https address and has no row yet
// is registered from its metadata document when CIMD is on; a row of such a client older than the cache time is
// refreshed from its document (a failed refresh keeps the row). A nil row means there is no such client; a *Refusal
// means the document could not be used.
func (s *Service) clientFor(ctx context.Context, clientID string) (*GetClientRow, error) {
	var row GetClientRow
	var missing bool
	if err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		row, err = clientByIDTx(ctx, tx, clientID)
		if errors.Is(err, errGone) {
			missing, err = true, nil
		}
		return err
	}); err != nil {
		return nil, err
	}
	cimd := strings.HasPrefix(clientID, "https://")
	if !missing {
		if row.ClientDiscoveryID != nil && row.UpdatedAt != nil && s.now().Sub(*row.UpdatedAt) > CIMDDefaultTTL && s.cimdAllowed(clientID) {
			s.refreshClient(ctx, clientID)
			_ = s.read(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
				row, err = clientByIDTx(ctx, tx, clientID)
				return err
			})
		}
		return &row, nil
	}
	if !cimd || !s.cfg.CIMD {
		return nil, nil
	}
	if !s.cimdAllowed(clientID) {
		return nil, refuse("invalid_client", "client metadata documents are not accepted from this address")
	}
	doc, err := s.fetchDocument(ctx, clientID)
	if err != nil {
		return nil, refuse("invalid_client", err.Error())
	}
	rowID, err := Random(32, Alphanumeric)
	if err != nil {
		return nil, err
	}
	linkID, err := Random(32, Alphanumeric)
	if err != nil {
		return nil, err
	}
	id := "cimd"
	if err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		if err := insertClientTx(ctx, tx, clientInsert(rowID, clientID, &id, doc.NewClient, s.now())); err != nil {
			return err
		}
		return linkClientResourceTx(ctx, tx, linkID, clientID, s.id.MCPResource)
	}); err != nil {
		return nil, err
	}
	err = s.read(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
		row, err = clientByIDTx(ctx, tx, clientID)
		return err
	})
	return &row, err
}

// refreshClient reloads a document client from its document; it keeps the stored client when the document fails.
func (s *Service) refreshClient(ctx context.Context, clientID string) {
	doc, err := s.fetchDocument(ctx, clientID)
	if err != nil {
		s.log.Warn("oauth: client document refresh failed", "client", clientID, "error", err.Error())
		return
	}
	c := doc.NewClient
	now := s.now()
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		return updateClientDocumentTx(ctx, tx, UpdateClientFromDocumentParams{
			ClientID: clientID, Name: c.Name, Uri: c.URI, Icon: c.Icon, Contacts: c.Contacts, Tos: c.TOS, Policy: c.Policy,
			RedirectUris: c.RedirectURIs, TokenEndpointAuthMethod: &c.AuthMethod, GrantTypes: c.GrantTypes,
			ResponseTypes: c.ResponseTypes, Scopes: c.Scopes, Now: &now,
		})
	})
	if err != nil {
		s.log.Warn("oauth: client document refresh failed", "client", clientID, "error", err.Error())
	}
}
