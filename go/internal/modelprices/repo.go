package modelprices

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
)

// list returns the prices of a project, by model, provider and start date.
func list(ctx context.Context, tx db.TenantTx, tenantID, projectID string) ([]StoredPrice, error) {
	rows, err := New(db.Q(tx)).ListPrices(ctx, ListPricesParams{TenantID: tenantID, ProjectID: projectID})
	if err != nil {
		return nil, fmt.Errorf("list model prices: %w", err)
	}
	out := make([]StoredPrice, len(rows))
	for i, row := range rows {
		if out[i], err = storedPriceOf(row); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// lockRoom serializes the writers that add a price to the project, and counts its prices.
func lockRoom(ctx context.Context, tx db.TenantTx, tenantID, projectID string) (int64, error) {
	queries := New(db.Q(tx))
	if err := queries.LockPrices(ctx, "model_prices:"+projectID); err != nil {
		return 0, fmt.Errorf("lock model prices: %w", err)
	}
	n, err := queries.CountPrices(ctx, CountPricesParams{TenantID: tenantID, ProjectID: projectID})
	if err != nil {
		return 0, fmt.Errorf("count model prices: %w", err)
	}
	return n, nil
}

// insert inserts a price; one the project has for the same provider, model and start date is a CONFLICT.
func insert(ctx context.Context, tx db.TenantTx, p InsertPriceParams) (StoredPrice, error) {
	row, err := New(db.Q(tx)).InsertPrice(ctx, p)
	return written(ListPricesRow(row), err, "insert model price")
}

// update replaces a price; NOT_FOUND when the project has no such price, CONFLICT as insert.
func update(ctx context.Context, tx db.TenantTx, p UpdatePriceParams) (StoredPrice, error) {
	row, err := New(db.Q(tx)).UpdatePrice(ctx, p)
	return written(ListPricesRow(row), err, "update model price")
}

// written maps the result of a write of one price.
func written(row ListPricesRow, err error, what string) (StoredPrice, error) {
	if constraint, ok := db.UniqueViolation(err); ok && constraint == "model_price_uq" {
		return StoredPrice{}, apierr.NewConflict(priceTakenMessage)
	}
	if row, err = lookup.Or(row, err, what, apierr.NewNotFound(priceNotFoundMessage)); err != nil {
		return StoredPrice{}, err
	}
	return storedPriceOf(row)
}

// remove deletes a price; NOT_FOUND when the project has no such price.
func remove(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) error {
	n, err := New(db.Q(tx)).DeletePrice(ctx, DeletePriceParams{TenantID: tenantID, ProjectID: projectID, ID: id})
	return lookup.Affected(n, err, "delete model price", apierr.NewNotFound(priceNotFoundMessage))
}

// storedPriceOf is a row as the rules read it.
func storedPriceOf(r ListPricesRow) (StoredPrice, error) {
	var failed error
	rate := func(text string) Rate {
		n, ok := ParseRate(text)
		if !ok {
			failed = fmt.Errorf("model price %s holds an invalid amount %q", r.ID, text)
		}
		return n
	}
	optional := func(text *string) *Rate {
		if text == nil {
			return nil
		}
		n := rate(*text)
		return &n
	}
	out := StoredPrice{
		Source: SourceProject, ID: r.ID, Provider: r.Provider, Model: r.Model, ValidFrom: r.ValidFrom,
		Rates: Rates{
			Input: rate(r.InputUsd), Output: rate(r.OutputUsd),
			CacheRead: optional(r.CacheReadUsd), CacheWrite: optional(r.CacheWriteUsd),
		},
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	return out, failed
}

// holdPrice is one price of a project, locked until the transaction ends; NOT_FOUND when there is none.
func holdPrice(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) (StoredPrice, error) {
	row, err := New(db.Q(tx)).GetPrice(ctx, GetPriceParams{TenantID: tenantID, ProjectID: projectID, ID: id})
	return written(ListPricesRow(row), err, "get model price")
}
