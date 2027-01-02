package llmconnections

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/llm"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/names"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/projectscope"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// testTimeout is how long a connection test, or a read of the models, waits for the provider.
const testTimeout = 15 * time.Second

// Meter takes a unit of a per-day limit of an organization.
type Meter interface {
	ConsumeDaily(ctx context.Context, tenantID string, name limits.Name, at time.Time) (bool, error)
}

// Config is what the server settings say about the connections.
type Config struct {
	// AuthSecret seals the stored keys.
	AuthSecret string
	// AllowPrivate is the setting of the operator that lets a compatible server be on a private or loopback address.
	AllowPrivate bool
}

// Service holds the use cases of the model connections.
type Service struct {
	pool  *db.Pool
	cfg   Config
	meter Meter
	trail audit.Source
	now   func() time.Time
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool, cfg Config, meter Meter, trail audit.Source) *Service {
	return &Service{pool: pool, cfg: cfg, meter: meter, trail: trail, now: time.Now}
}

// Connection is a model connection as it may be shown: without its key.
type Connection struct {
	ID, Name   string
	Provider   llm.Provider
	BaseURL    string
	KeyState   KeyState
	KeyLast4   string
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

func (s *Service) view(r LlmConnection) Connection {
	state := KeyNone
	if r.SecretSealed != "" {
		state = KeySet
		if _, ok := secretbox.Decrypt(r.SecretSealed, s.cfg.AuthSecret); !ok {
			state = KeyNeedsNewKey
		}
	}
	return Connection{
		ID: r.ID, Name: r.Name, Provider: llm.Provider(r.Provider), BaseURL: r.BaseUrl,
		KeyState: state, KeyLast4: r.SecretLast4, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt,
	}
}

func (s *Service) row(ctx context.Context, c tenant.Context, projectID, id string) (out LlmConnection, err error) {
	err = projectscope.Run(ctx, s.pool, c, projectID, true, func(ctx context.Context, tx db.TenantTx) error {
		out, err = find(ctx, tx, keyOf(c, projectID, id), false)
		return err
	})
	return out, err
}

// keyOf is what names one connection of the caller.
func keyOf(c tenant.Context, projectID, id string) GetConnectionParams {
	return GetConnectionParams{TenantID: c.TenantID, ProjectID: projectID, ID: id}
}

// List returns the connections of a project, oldest first.
func (s *Service) List(ctx context.Context, c tenant.Context, projectID string) (out []Connection, err error) {
	err = projectscope.Run(ctx, s.pool, c, projectID, true, func(ctx context.Context, tx db.TenantTx) error {
		rows, err := list(ctx, tx, c.TenantID, projectID)
		out = slicesx.Map(rows, s.view)
		return err
	})
	return out, err
}

// NewConnection is a connection to add to a project.
type NewConnection struct {
	Name     string
	Provider llm.Provider
	BaseURL  string
	APIKey   string
}

// Create adds a connection and seals its key.
func (s *Service) Create(ctx context.Context, c tenant.Context, projectID string, n NewConnection) (Connection, error) {
	name, err := names.Trim(n.Name, maxNameLength)
	if err != nil {
		return Connection{}, err
	}
	key, err := cleanKey(n.APIKey)
	if err != nil {
		return Connection{}, err
	}
	baseURL := cleanBaseURL(n.BaseURL)
	if err := checkShape(n.Provider, baseURL, key != ""); err != nil {
		return Connection{}, err
	}
	if baseURL != "" {
		if err := s.checkEndpoint(ctx, baseURL); err != nil {
			return Connection{}, err
		}
	}
	sealed, err := s.seal(key)
	if err != nil {
		return Connection{}, err
	}
	createdBy := c.AuditRef()
	var row LlmConnection
	err = audit.InProject(ctx, s.trail, s.pool, c, projectID, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder) error {
		row, err = insert(ctx, tx, InsertConnectionParams{
			ID: uuid.NewString(), TenantID: c.TenantID, ProjectID: projectID, Name: name, Provider: string(n.Provider),
			BaseUrl: baseURL, SecretSealed: sealed, SecretLast4: lastCharacters(key), CreatedBy: &createdBy,
		})
		if err != nil {
			return err
		}
		e := connectionEvent(audit.LLMConnectionCreated, row)
		e.After = connectionFields(row)
		if key != "" {
			e.Secrets = []audit.Secret{audit.SecretSet(keySecret)}
		}
		return rec.Record(ctx, tx, e)
	})
	if err != nil {
		return Connection{}, err
	}
	return s.view(row), nil
}

// checkEndpoint refuses a base URL that a connection may not reach. It looks the name up, so it runs outside a
// transaction. The address is checked again on every call.
func (s *Service) checkEndpoint(ctx context.Context, baseURL string) error {
	err := llm.CheckEndpoint(ctx, llm.Config{Provider: llm.OpenAICompatible, BaseURL: baseURL, AllowPrivate: s.cfg.AllowPrivate})
	switch {
	case errors.Is(err, llm.ErrRefusedAddress):
		return apierr.NewInvalid(baseURLRefused, fieldBaseURL)
	case err != nil:
		return apierr.NewInvalid(baseURLInvalid, fieldBaseURL)
	}
	return nil
}

// seal encrypts a key for storage; no key stays empty.
func (s *Service) seal(key string) (string, error) {
	if key == "" {
		return "", nil
	}
	sealed, err := secretbox.Encrypt(key, s.cfg.AuthSecret)
	if err != nil {
		return "", fmt.Errorf("seal model key: %w", err)
	}
	return sealed, nil
}

// Patch is what to change in a connection; a nil value stays as it is. An empty APIKey removes the key of a
// compatible server. The provider cannot change.
type Patch struct {
	Name, BaseURL, APIKey *string
}

// Update changes a connection. A new base URL needs the key in the same patch, so that a stored key is never sent to
// another host.
func (s *Service) Update(ctx context.Context, c tenant.Context, projectID, id string, p Patch) (Connection, error) {
	p, sealed, err := s.prepare(p)
	if err != nil {
		return Connection{}, err
	}
	before, err := s.row(ctx, c, projectID, id)
	if err != nil {
		return Connection{}, err
	}
	if p.BaseURL != nil && *p.BaseURL != before.BaseUrl && *p.BaseURL != "" && llm.Provider(before.Provider).Compatible() {
		if err := s.checkEndpoint(ctx, *p.BaseURL); err != nil {
			return Connection{}, err
		}
	}
	var row LlmConnection
	err = s.onConnection(ctx, c, projectID, id, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder, current LlmConnection) (err error) {
		next, err := apply(current, p, sealed)
		if err != nil {
			return err
		}
		if row, err = update(ctx, tx, next); err != nil {
			return err
		}
		e := connectionEvent(audit.LLMConnectionUpdated, row)
		e.Before, e.After = connectionFields(current), connectionFields(row)
		e.Secrets = keyChange(current.SecretSealed != "", p.APIKey)
		return rec.Record(ctx, tx, e)
	})
	if err != nil {
		return Connection{}, err
	}
	return s.view(row), nil
}

// prepare validates and cleans the values of a patch, and seals its key.
func (s *Service) prepare(p Patch) (Patch, string, error) {
	if p.Name == nil && p.BaseURL == nil && p.APIKey == nil {
		return p, "", apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{}, Message: nothingToChange}})
	}
	if p.Name != nil {
		name, err := names.Trim(*p.Name, maxNameLength)
		if err != nil {
			return p, "", err
		}
		p.Name = &name
	}
	if p.BaseURL != nil {
		baseURL := cleanBaseURL(*p.BaseURL)
		p.BaseURL = &baseURL
	}
	if p.APIKey == nil {
		return p, "", nil
	}
	key, err := cleanKey(*p.APIKey)
	if err != nil {
		return p, "", err
	}
	p.APIKey = &key
	sealed, err := s.seal(key)
	return p, sealed, err
}

// apply is the row after a prepared patch.
func apply(current LlmConnection, p Patch, sealed string) (UpdateConnectionParams, error) {
	next := UpdateConnectionParams{
		TenantID: current.TenantID, ProjectID: current.ProjectID, ID: current.ID,
		Name: current.Name, BaseUrl: current.BaseUrl, SecretSealed: current.SecretSealed, SecretLast4: current.SecretLast4,
	}
	if p.Name != nil {
		next.Name = *p.Name
	}
	if p.BaseURL != nil {
		next.BaseUrl = *p.BaseURL
	}
	if p.APIKey != nil {
		next.SecretSealed, next.SecretLast4 = sealed, lastCharacters(*p.APIKey)
	}
	if next.BaseUrl != current.BaseUrl && p.APIKey == nil && current.SecretSealed != "" {
		return next, apierr.NewInvalid(keyAgainRequired, fieldAPIKey)
	}
	return next, checkShape(llm.Provider(current.Provider), next.BaseUrl, next.SecretSealed != "")
}

// Delete removes a connection and its key.
func (s *Service) Delete(ctx context.Context, c tenant.Context, projectID, id string) error {
	return s.onConnection(ctx, c, projectID, id, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder, current LlmConnection) (err error) {
		if err := remove(ctx, tx, c.TenantID, projectID, id); err != nil {
			return err
		}
		e := connectionEvent(audit.LLMConnectionDeleted, current)
		e.Before, e.Secrets = connectionFields(current), keyChange(current.SecretSealed != "", new(""))
		return rec.Record(ctx, tx, e)
	})
}

// onConnection runs change on a connection of the project, locked, with the recorder of the organization.
func (s *Service) onConnection(ctx context.Context, c tenant.Context, projectID, id string,
	change func(ctx context.Context, tx db.TenantTx, rec audit.Recorder, current LlmConnection) error,
) error {
	return audit.InProject(ctx, s.trail, s.pool, c, projectID, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder) error {
		current, err := find(ctx, tx, keyOf(c, projectID, id), true)
		if err != nil {
			return err
		}
		return change(ctx, tx, rec, current)
	})
}

// keySecret names the key of a connection in the audit trail.
const keySecret = "apiKey"

// keyChange is what a change did to the key of a connection: key is the new one, empty to remove it, nil to keep it.
func keyChange(had bool, key *string) []audit.Secret {
	switch {
	case key == nil || (!had && *key == ""):
		return nil
	case *key == "":
		return []audit.Secret{audit.SecretRemoved(keySecret)}
	case had:
		return []audit.Secret{audit.SecretReplaced(keySecret)}
	}
	return []audit.Secret{audit.SecretSet(keySecret)}
}

func connectionEvent(action audit.Action, r LlmConnection) audit.Event {
	return audit.Event{Action: action, ProjectID: r.ProjectID, TargetID: r.ID, TargetLabel: r.Name}
}

// connectionFields is what the audit trail holds of a connection: never its key.
func connectionFields(r LlmConnection) audit.LLMConnectionFields {
	return audit.LLMConnectionFields{Name: r.Name, Provider: r.Provider, BaseURL: r.BaseUrl}
}
