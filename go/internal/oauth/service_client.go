package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
)

// clientInsert turns a client to store into the parameters of its row.
func clientInsert(id, clientID string, discovery *string, c NewClient, metadata []byte, now time.Time) InsertClientParams {
	return InsertClientParams{
		ID: id, ClientID: clientID, ClientDiscoveryID: discovery, Name: c.Name, Uri: c.URI, Icon: c.Icon, Contacts: c.Contacts,
		Tos: c.TOS, Policy: c.Policy, SoftwareID: c.SoftwareID, SoftwareVersion: c.SoftwareVersion, RedirectUris: c.RedirectURIs,
		TokenEndpointAuthMethod: &c.AuthMethod, ApplicationType: c.AppType, GrantTypes: c.GrantTypes, ResponseTypes: c.ResponseTypes,
		Scopes: c.Scopes, Metadata: metadata, Jwks: c.Jwks, JwksUri: c.JwksURI, Now: &now,
	}
}

// hasRoom is true when the registration limits (per hour and in total) allow one more client.
func (s *Service) hasRoom(ctx context.Context, now time.Time) (bool, error) {
	var room bool
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		recent, err := countDynamicClientsTx(ctx, tx, now.Add(-time.Hour), now)
		if err != nil {
			return err
		}
		total, err := countDynamicClientsTx(ctx, tx, time.Time{}, now)
		room = recent < DCRMaxPerHour && total < DCRMaxClients
		return err
	})
	return room, err
}

// twoIDs returns the row ids of a new client and of its link to the resource.
func twoIDs() (string, string, error) {
	a, err := randx.String(32, randx.Alphanumeric)
	if err != nil {
		return "", "", err
	}
	b, err := randx.String(32, randx.Alphanumeric)
	return a, b, err
}

// RegisterClient registers a public client (RFC 7591) after the limits of LimitDynamicRegistration and the room check
// (counted in the database, so it holds on every instance). It returns the body of the 201 response.
func (s *Service) RegisterClient(ctx context.Context, body map[string]any) (map[string]any, error) {
	c, refusal := LimitDynamicRegistration(body, s.cfg.DCRRedirectHosts)
	if refusal != nil {
		return nil, refusal
	}
	now := s.now()
	room, err := s.hasRoom(ctx, now)
	if err != nil {
		return nil, err
	}
	if !room {
		return nil, &RefusalError{Status: 429, Code: "temporarily_unavailable", Description: "too many clients registered recently, try again later"}
	}
	clientID, err := randx.String(32, randx.Letters)
	if err != nil {
		return nil, err
	}
	rowID, linkID, err := twoIDs()
	if err != nil {
		return nil, err
	}
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		if err := insertClientTx(ctx, tx, clientInsert(rowID, clientID, nil, c, nil, now)); err != nil {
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
	for k, v := range map[string]*string{
		"client_name": c.Name, "client_uri": c.URI, "logo_uri": c.Icon, "tos_uri": c.TOS,
		"policy_uri": c.Policy, "software_id": c.SoftwareID, "software_version": c.SoftwareVersion,
	} {
		if v != nil {
			out[k] = *v
		}
	}
	if len(c.Contacts) > 0 {
		out["contacts"] = c.Contacts
	}
	return out, nil
}

// document reads the metadata document of a client: the one a test registered, or the one the fetcher reads.
func (s *Service) document(ctx context.Context, clientID string) ([]byte, time.Duration, error) {
	if v, ok := s.docs.Load(clientID); ok {
		if b, ok := v.([]byte); ok {
			return b, CIMDDefaultTTL, nil
		}
	}
	if s.fetch == nil {
		return nil, 0, fetchError(fetchFailure)
	}
	return s.fetch(ctx, clientID, FetchDocument)
}

func (s *Service) cimdAllowed(raw string) bool {
	u, ok := CIMDClientURL(raw)
	return ok && s.cfg.CIMD && (len(s.cfg.CIMDHosts) == 0 || slices.Contains(s.cfg.CIMDHosts, u.Hostname()))
}

// documentRetryAfter is how long a client id whose document failed is left alone: its authorization requests fail with
// the same refusal, and a stored client keeps being served from its row (stale-if-error), without a new fetch.
const documentRetryAfter = 5 * time.Minute

// maxFailedDocs bounds the memory of failed fetches; past it a new failure is not remembered.
const maxFailedDocs = 1000

// failedDocument is the failure of a fetch, kept until `until`.
type failedDocument struct {
	err   error
	until time.Time
}

// fetchDocument reads and validates the document of a client id. A failure is remembered for documentRetryAfter and
// answered again without a fetch; an ended context is not a failure of the document.
func (s *Service) fetchDocument(ctx context.Context, clientID string) (CIMDDocument, error) {
	now := s.now()
	if v, ok := s.failedDocs.Load(clientID); ok {
		if f, ok := v.(failedDocument); ok && now.Before(f.until) {
			return CIMDDocument{}, f.err
		}
		s.failedDocs.Delete(clientID)
	}
	doc, err := s.readDocument(ctx, clientID)
	if err != nil && ctx.Err() == nil {
		s.rememberFailure(clientID, err, now)
	}
	return doc, err
}

func (s *Service) rememberFailure(clientID string, err error, now time.Time) {
	n := 0
	s.failedDocs.Range(func(k, v any) bool {
		if f, ok := v.(failedDocument); ok && !now.Before(f.until) {
			s.failedDocs.Delete(k)
			return true
		}
		n++
		return true
	})
	if n < maxFailedDocs {
		s.failedDocs.Store(clientID, failedDocument{err: err, until: now.Add(documentRetryAfter)})
	}
}

func (s *Service) readDocument(ctx context.Context, clientID string) (CIMDDocument, error) {
	body, ttl, err := s.document(ctx, clientID)
	if err != nil {
		return CIMDDocument{}, refuse("invalid_client", err.Error())
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil || doc == nil {
		return CIMDDocument{}, refuse("invalid_client", "Metadata document is not valid JSON")
	}
	out, err := ParseCIMDDocument(clientID, originText(s.id.Base()), doc)
	var ref *RefusalError
	switch {
	case errors.As(err, &ref):
		return CIMDDocument{}, ref
	case err != nil:
		return CIMDDocument{}, refuse("invalid_client", err.Error())
	}
	out.TTL = ttl
	return out, nil
}

// storedClient reads the client row; missing is true when there is none.
func (s *Service) storedClient(ctx context.Context, clientID string) (GetClientRow, bool, error) {
	var row GetClientRow
	var missing bool
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		row, err = clientByIDTx(ctx, tx, clientID)
		if errors.Is(err, errGone) {
			missing, err = true, nil
		}
		return err
	})
	return row, missing, err
}

// clientFor returns the client of an authorization request. A client id that is an https address and has no row yet
// is registered from its metadata document when CIMD is on; a row of such a client older than the cache time is
// refreshed from its document (a failed refresh keeps the row). A nil row means there is no such client; a *RefusalError
// means the document could not be used.
func (s *Service) clientFor(ctx context.Context, clientID string) (*GetClientRow, error) {
	row, missing, err := s.storedClient(ctx, clientID)
	if err != nil {
		return nil, err
	}
	if !missing {
		if row.ClientDiscoveryID != nil && row.UpdatedAt != nil && s.now().Sub(*row.UpdatedAt) >= CIMDTTL(row.Metadata) && s.cimdAllowed(clientID) {
			s.refreshClient(ctx, clientID)
			if again, _, err := s.storedClient(ctx, clientID); err == nil {
				row = again
			}
		}
		return &row, nil
	}
	if !strings.HasPrefix(clientID, "https://") || !s.cfg.CIMD {
		return nil, nil
	}
	if err := s.registerFromDocument(ctx, clientID); err != nil {
		return nil, err
	}
	row, _, err = s.storedClient(ctx, clientID)
	return &row, err
}

// registerFromDocument fetches the metadata document of a client id and stores the client it describes.
func (s *Service) registerFromDocument(ctx context.Context, clientID string) error {
	if _, err := ValidateClientIDURL(clientID); err != nil {
		return refuse("invalid_client", err.Error())
	}
	if !s.cimdAllowed(clientID) {
		return refuse("invalid_client", "client_id URL is not permitted by the server's fetch policy")
	}
	doc, err := s.fetchDocument(ctx, clientID)
	if err != nil {
		return err
	}
	rowID, linkID, err := twoIDs()
	if err != nil {
		return err
	}
	id := "cimd"
	return s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		if err := insertClientTx(ctx, tx, clientInsert(rowID, clientID, &id, doc.NewClient, CIMDMetadata(doc.TTL), s.now())); err != nil {
			return err
		}
		return linkClientResourceTx(ctx, tx, linkID, clientID, s.id.MCPResource)
	})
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
			ResponseTypes: c.ResponseTypes, Scopes: c.Scopes, Metadata: CIMDMetadata(doc.TTL), Jwks: c.Jwks, JwksUri: c.JwksURI, Now: &now,
		})
	})
	if err != nil {
		s.log.Warn("oauth: client document refresh failed", "client", clientID, "error", err.Error())
	}
}
