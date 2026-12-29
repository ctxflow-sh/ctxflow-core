package llmconnections

import (
	"context"
	"errors"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/llm"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/projectscope"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// ErrNeedsNewKey is the failure to use a connection whose stored key can no longer be opened.
var ErrNeedsNewKey = errors.New("the stored key can no longer be opened: enter it again")

// client returns a client for a stored connection, with its key opened.
func (s *Service) client(r LlmConnection) (*llm.Client, error) {
	key := ""
	if r.SecretSealed != "" {
		var ok bool
		if key, ok = secretbox.Decrypt(r.SecretSealed, s.cfg.AuthSecret); !ok {
			return nil, ErrNeedsNewKey
		}
	}
	return llm.New(llm.Config{Provider: llm.Provider(r.Provider), BaseURL: r.BaseUrl, AllowPrivate: s.cfg.AllowPrivate}, key)
}

// Open returns a client for a connection of the project, ready to call its model, and records the use. The error is
// NOT_FOUND, ErrNeedsNewKey, or an error of package llm.
func (s *Service) Open(ctx context.Context, c tenant.Context, projectID, id string) (client *llm.Client, out Connection, err error) {
	err = projectscope.Run(ctx, s.pool, c, projectID, false, func(ctx context.Context, tx db.TenantTx) error {
		row, err := find(ctx, tx, keyOf(c, projectID, id), false)
		if err != nil {
			return err
		}
		if client, err = s.client(row); err != nil {
			return err
		}
		out = s.view(row)
		return touch(ctx, tx, c.TenantID, projectID, id)
	})
	return client, out, err
}

// Failure says why a connection test failed.
type Failure string

// The failures of a test.
const (
	FailureNone           Failure = ""
	FailureNeedsNewKey    Failure = "needs_new_key"
	FailureKeyRejected    Failure = "key_rejected"
	FailureRateLimited    Failure = "rate_limited"
	FailureTimeout        Failure = "timeout"
	FailureRefusedAddress Failure = "refused_address"
	FailureUnavailable    Failure = "unavailable"
	FailureRejected       Failure = "rejected"
)

var failures = []struct {
	err     error
	failure Failure
}{
	{ErrNeedsNewKey, FailureNeedsNewKey},
	{llm.ErrKeyRejected, FailureKeyRejected},
	{llm.ErrRateLimited, FailureRateLimited},
	{llm.ErrTimeout, FailureTimeout},
	{llm.ErrRefusedAddress, FailureRefusedAddress},
	{llm.ErrUnavailable, FailureUnavailable},
}

func failureOf(err error) Failure {
	if err == nil {
		return FailureNone
	}
	for _, f := range failures {
		if errors.Is(err, f.err) {
			return f.failure
		}
	}
	return FailureRejected
}

// Test asks the provider of a connection whether it accepts the key, which costs no tokens. The result is not stored.
// It takes a unit of the daily limit of the organization, and calls the provider outside any transaction.
func (s *Service) Test(ctx context.Context, c tenant.Context, projectID, id string) (Failure, error) {
	row, err := s.row(ctx, c, projectID, id)
	if err != nil {
		return FailureNone, err
	}
	client, err := s.client(row)
	if err != nil {
		return failureOf(err), nil
	}
	if err := s.spend(ctx, c.TenantID, limits.ModelTestsPerDay, testLimitMessage); err != nil {
		return FailureNone, err
	}
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	err = client.Check(ctx)
	if errors.Is(err, context.Canceled) {
		return FailureNone, err
	}
	return failureOf(err), nil
}

// spend takes one unit of a daily limit of the organization; RATE_LIMITED with message when it is used up.
func (s *Service) spend(ctx context.Context, tenantID string, name limits.Name, message string) error {
	taken, err := s.meter.ConsumeDaily(ctx, tenantID, name, s.now())
	if err == nil && !taken {
		err = apierr.New(apierr.RateLimited, message)
	}
	return err
}

// ModelList is the models of a connection, or why they could not be read.
type ModelList struct {
	Models []llm.Model
	// Truncated says that the provider has more models than were read.
	Truncated bool
	Failure   Failure
}

// Models asks the provider of a connection for its models, which costs no tokens. Nothing is stored. It takes a unit of
// its own daily limit of the organization, and calls the provider outside any transaction.
func (s *Service) Models(ctx context.Context, c tenant.Context, projectID, id string) (ModelList, error) {
	row, err := s.row(ctx, c, projectID, id)
	if err != nil {
		return ModelList{}, err
	}
	client, err := s.client(row)
	if err != nil {
		return ModelList{Failure: failureOf(err)}, nil
	}
	if err := s.spend(ctx, c.TenantID, limits.ModelListsPerDay, listLimitMessage); err != nil {
		return ModelList{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	models, truncated, err := client.Models(ctx)
	if errors.Is(err, context.Canceled) {
		return ModelList{}, err
	}
	return ModelList{Models: models, Truncated: truncated, Failure: failureOf(err)}, nil
}
