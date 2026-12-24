package modelprices

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/projectscope"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// Entitler gives the entitlements (the limits) of a tenant.
type Entitler interface {
	Entitlements(ctx context.Context, tenantID string) (license.Entitlements, error)
}

// Service holds the use cases of the model prices.
type Service struct {
	pool *db.Pool
	ent  Entitler
	list *Catalog
}

// NewService returns a Service that works on pool; list is the list prices of the server, nil for none.
func NewService(pool *db.Pool, ent Entitler, list *Catalog) *Service {
	return &Service{pool: pool, ent: ent, list: list}
}

// StoredPrice is a price the project set, with its dates.
type StoredPrice struct {
	Price
	CreatedAt, UpdatedAt time.Time
}

// Books reads the price book of a project for a reader of costs.
type Books struct {
	// List is the list prices of the server; nil for none.
	List *Catalog
}

// Book is the price book of a project, read in the transaction of the caller, which must be in that project.
func (b Books) Book(ctx context.Context, tx db.TenantTx, tenantID, projectID string) (Book, error) {
	rows, err := list(ctx, tx, tenantID, projectID)
	if err != nil {
		return Book{}, err
	}
	return NewBook(slicesx.Map(rows, func(p StoredPrice) Price { return p.Price }), b.List.Current()), nil
}

// List returns the prices of a project, by model, provider and start date.
func (s *Service) List(ctx context.Context, c tenant.Context, projectID string) (out []StoredPrice, err error) {
	err = projectscope.Run(ctx, s.pool, c, projectID, true, func(ctx context.Context, tx db.TenantTx) error {
		out, err = list(ctx, tx, c.TenantID, projectID)
		return err
	})
	return out, err
}

// ListPrices returns the list prices whose model or provider holds query, whatever its case: at most limit of them.
// The project must be one of the caller.
func (s *Service) ListPrices(ctx context.Context, c tenant.Context, projectID, query string, limit int) (out ListPage, err error) {
	err = projectscope.Run(ctx, s.pool, c, projectID, true, func(context.Context, db.TenantTx) error { return nil })
	if err != nil {
		return ListPage{}, err
	}
	return s.list.Search(query, limit), nil
}

// Create adds a price to a project.
func (s *Service) Create(ctx context.Context, c tenant.Context, projectID string, in PriceInput) (out StoredPrice, err error) {
	p, err := parsePrice(in)
	if err != nil {
		return StoredPrice{}, err
	}
	ent, err := s.ent.Entitlements(ctx, c.TenantID)
	if err != nil {
		return StoredPrice{}, err
	}
	createdBy := c.AuditRef()
	err = projectscope.Run(ctx, s.pool, c, projectID, false, func(ctx context.Context, tx db.TenantTx) error {
		n, err := lockRoom(ctx, tx, c.TenantID, projectID)
		if err != nil {
			return err
		}
		if err := limits.Effective(ent.Limits).Check(limits.ModelPricesMax, n); err != nil {
			return err
		}
		out, err = insert(ctx, tx, InsertPriceParams{
			ID: uuid.NewString(), TenantID: c.TenantID, ProjectID: projectID, Provider: p.Provider, Model: p.Model,
			ValidFrom: p.ValidFrom, InputUsd: p.Rates.Input.String(), OutputUsd: p.Rates.Output.String(),
			CacheReadUsd: rateText(p.Rates.CacheRead), CacheWriteUsd: rateText(p.Rates.CacheWrite), CreatedBy: &createdBy,
		})
		return err
	})
	return out, err
}

// Update replaces a whole price.
func (s *Service) Update(ctx context.Context, c tenant.Context, projectID, id string, in PriceInput) (out StoredPrice, err error) {
	p, err := parsePrice(in)
	if err != nil {
		return StoredPrice{}, err
	}
	err = projectscope.Run(ctx, s.pool, c, projectID, false, func(ctx context.Context, tx db.TenantTx) error {
		out, err = update(ctx, tx, UpdatePriceParams{
			TenantID: c.TenantID, ProjectID: projectID, ID: id, Provider: p.Provider, Model: p.Model,
			ValidFrom: p.ValidFrom, InputUsd: p.Rates.Input.String(), OutputUsd: p.Rates.Output.String(),
			CacheReadUsd: rateText(p.Rates.CacheRead), CacheWriteUsd: rateText(p.Rates.CacheWrite),
		})
		return err
	})
	return out, err
}

// Delete removes a price.
func (s *Service) Delete(ctx context.Context, c tenant.Context, projectID, id string) error {
	return projectscope.Run(ctx, s.pool, c, projectID, false, func(ctx context.Context, tx db.TenantTx) error {
		return remove(ctx, tx, c.TenantID, projectID, id)
	})
}

// rateText is a price as it is stored; nil for none.
func rateText(r *Rate) *string {
	if r == nil {
		return nil
	}
	text := r.String()
	return &text
}
