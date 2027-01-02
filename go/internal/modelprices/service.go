package modelprices

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/projectscope"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// Entitler gives the entitlements (the limits) of a tenant.
type Entitler interface {
	Entitlements(ctx context.Context, tenantID string) (license.Entitlements, error)
}

// Service holds the use cases of the model prices.
type Service struct {
	pool  *db.Pool
	ent   Entitler
	list  *Catalog
	trail audit.Source
}

// NewService returns a Service that works on pool; list is the list prices of the server, nil for none.
func NewService(pool *db.Pool, ent Entitler, list *Catalog, trail audit.Source) *Service {
	return &Service{pool: pool, ent: ent, list: list, trail: trail}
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
	err = audit.InProject(ctx, s.trail, s.pool, c, projectID, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder) error {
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
			CacheReadUsd: ptrx.Text(p.Rates.CacheRead), CacheWriteUsd: ptrx.Text(p.Rates.CacheWrite), CreatedBy: &createdBy,
		})
		if err != nil {
			return err
		}
		e := priceEvent(audit.ModelPriceCreated, projectID, out)
		e.After = priceFields(out)
		return rec.Record(ctx, tx, e)
	})
	return out, err
}

// Update replaces a whole price.
func (s *Service) Update(ctx context.Context, c tenant.Context, projectID, id string, in PriceInput) (out StoredPrice, err error) {
	p, err := parsePrice(in)
	if err != nil {
		return StoredPrice{}, err
	}
	err = s.onPrice(ctx, c, projectID, id, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder, before StoredPrice) (err error) {
		out, err = update(ctx, tx, UpdatePriceParams{
			TenantID: c.TenantID, ProjectID: projectID, ID: id, Provider: p.Provider, Model: p.Model,
			ValidFrom: p.ValidFrom, InputUsd: p.Rates.Input.String(), OutputUsd: p.Rates.Output.String(),
			CacheReadUsd: ptrx.Text(p.Rates.CacheRead), CacheWriteUsd: ptrx.Text(p.Rates.CacheWrite),
		})
		if err != nil {
			return err
		}
		e := priceEvent(audit.ModelPriceReplaced, projectID, out)
		e.Before, e.After = priceFields(before), priceFields(out)
		return rec.Record(ctx, tx, e)
	})
	return out, err
}

// Delete removes a price.
func (s *Service) Delete(ctx context.Context, c tenant.Context, projectID, id string) error {
	return s.onPrice(ctx, c, projectID, id, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder, before StoredPrice) (err error) {
		if err := remove(ctx, tx, c.TenantID, projectID, id); err != nil {
			return err
		}
		e := priceEvent(audit.ModelPriceDeleted, projectID, before)
		e.Before = priceFields(before)
		return rec.Record(ctx, tx, e)
	})
}

// onPrice runs change on a price of the project, locked, with the recorder of the organization.
func (s *Service) onPrice(ctx context.Context, c tenant.Context, projectID, id string,
	change func(ctx context.Context, tx db.TenantTx, rec audit.Recorder, before StoredPrice) error,
) error {
	return audit.InProject(ctx, s.trail, s.pool, c, projectID, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder) error {
		before, err := holdPrice(ctx, tx, c.TenantID, projectID, id)
		if err != nil {
			return err
		}
		return change(ctx, tx, rec, before)
	})
}

func priceEvent(action audit.Action, projectID string, p StoredPrice) audit.Event {
	return audit.Event{Action: action, ProjectID: projectID, TargetID: p.ID, TargetLabel: p.Model}
}

// priceFields is what the audit trail holds of a price.
func priceFields(p StoredPrice) audit.ModelPriceFields {
	return audit.ModelPriceFields{
		Provider: p.Provider, Model: p.Model, ValidFrom: wire.ISOPtr(p.ValidFrom),
		InputUSD: p.Rates.Input.String(), OutputUSD: p.Rates.Output.String(),
		CacheReadUSD: ptrx.Text(p.Rates.CacheRead), CacheWriteUSD: ptrx.Text(p.Rates.CacheWrite),
	}
}
