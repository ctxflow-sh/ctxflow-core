package modelprices

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// ModelPriceBody is a price of a model set in a project. Prices are decimal strings in USD per 1M tokens.
type ModelPriceBody struct {
	ID string `json:"id"`
	// Provider is in lower case; null for a price of any provider.
	Provider *string `json:"provider" nullable:"true"`
	Model    string  `json:"model"`
	// ValidFrom is when the price starts to apply; null for a price that is valid since ever.
	ValidFrom *string `json:"validFrom" nullable:"true" format:"date-time"`
	InputUSD  string  `json:"inputUsd"`
	OutputUSD string  `json:"outputUsd"`
	// CacheReadUSD and CacheWriteUSD are null when those tokens cost as input.
	CacheReadUSD  *string `json:"cacheReadUsd" nullable:"true"`
	CacheWriteUSD *string `json:"cacheWriteUsd" nullable:"true"`
	CreatedAt     string  `json:"createdAt" format:"date-time"`
	UpdatedAt     string  `json:"updatedAt" format:"date-time"`
}

func toBody(p StoredPrice) ModelPriceBody {
	return ModelPriceBody{
		ID: p.ID, Model: p.Model, ValidFrom: wire.ISOPtr(p.ValidFrom), InputUSD: p.Rates.Input.String(),
		OutputUSD: p.Rates.Output.String(), CacheReadUSD: ptrx.Text(p.Rates.CacheRead), CacheWriteUSD: ptrx.Text(p.Rates.CacheWrite),
		CreatedAt: wire.ISO(p.CreatedAt), UpdatedAt: wire.ISO(p.UpdatedAt), Provider: ptrx.NilIfZero(p.Provider),
	}
}

// ModelPriceInputBody is a price as a client writes it. Prices are decimal strings in USD per 1M tokens, of at most 6
// decimals and at most 1000000.
type ModelPriceInputBody struct {
	Model         string  `json:"model" doc:"Model name, matched exactly with the model of a call, 1 to 200 characters after trimming."`
	Provider      *string `json:"provider,omitempty" nullable:"true" doc:"Limits the price to one provider, at most 100 characters after trimming; null or absent for any."`
	ValidFrom     *string `json:"validFrom,omitempty" nullable:"true" format:"date-time" doc:"When the price starts to apply; null or absent for since ever."`
	InputUSD      string  `json:"inputUsd" pattern:"^\\d+(\\.\\d+)?$" doc:"USD per 1M input tokens, a decimal string with at most 6 decimals."`
	OutputUSD     string  `json:"outputUsd" pattern:"^\\d+(\\.\\d+)?$" doc:"USD per 1M output tokens, a decimal string with at most 6 decimals."`
	CacheReadUSD  *string `json:"cacheReadUsd,omitempty" nullable:"true" pattern:"^\\d+(\\.\\d+)?$" doc:"USD per 1M cache read tokens; null when they cost as input."`
	CacheWriteUSD *string `json:"cacheWriteUsd,omitempty" nullable:"true" pattern:"^\\d+(\\.\\d+)?$" doc:"USD per 1M cache write tokens; null when they cost as input."`
}

func inputOf(b ModelPriceInputBody) PriceInput {
	return PriceInput{
		Model: b.Model, Provider: b.Provider, ValidFrom: b.ValidFrom, InputUSD: b.InputUSD, OutputUSD: b.OutputUSD,
		CacheReadUSD: b.CacheReadUSD, CacheWriteUSD: b.CacheWriteUSD,
	}
}

type (
	listInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
	}
	createInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		Body      ModelPriceInputBody
	}
	pricePath struct {
		ProjectID string `path:"projectId" minLength:"1"`
		PriceID   string `path:"priceId" minLength:"1" doc:"The price: an id from listModelPrices."`
	}
	updateInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		PriceID   string `path:"priceId" minLength:"1" doc:"The price: an id from listModelPrices."`
		Body      ModelPriceInputBody
	}
	emptyOutput struct{}
)

const (
	pricesPath = "/projects/{projectId}/model-prices"
	pricePathT = pricesPath + "/{priceId}"
	resource   = "modelPrice"
)

var operation = api.ProjectOperations("Model prices")

// Register declares the operations of the model prices on a.
func Register(a *api.API, s *Service) {
	list := func(ctx context.Context, c tenant.Context, in *listInput) ([]StoredPrice, error) {
		return s.List(ctx, c, in.ProjectID)
	}
	api.Register(a, operation("listModelPrices", http.MethodGet, pricesPath, "Model prices of a project",
		"By model, provider and start date. Prices are in USD per 1M tokens.", apierr.NotFound),
		guard.Can(resource, "read"), api.RespondList(list, toBody))
	registerChanges(a, s)
	registerList(a, s)
}

func registerChanges(a *api.API, s *Service) {
	add := func(ctx context.Context, c tenant.Context, in *createInput) (StoredPrice, error) {
		return s.Create(ctx, c, in.ProjectID, inputOf(in.Body))
	}
	api.Register(a, operation("createModelPrice", http.MethodPost, pricesPath, "Add a model price",
		"409 `CONFLICT` when the project has a price with the same provider, model and start date, `LIMIT_EXCEEDED` at "+
			"`model_prices.max`. Owner and admin.", apierr.NotFound, apierr.Conflict, apierr.LimitExceeded),
		guard.Can(resource, "configure"), api.Respond(add, toBody))
	replace := func(ctx context.Context, c tenant.Context, in *updateInput) (StoredPrice, error) {
		return s.Update(ctx, c, in.ProjectID, in.PriceID, inputOf(in.Body))
	}
	api.Register(a, operation("updateModelPrice", http.MethodPut, pricePathT, "Replace a model price",
		"409 `CONFLICT` when the project has another price with the same provider, model and start date. Owner and admin.",
		apierr.NotFound, apierr.Conflict),
		guard.Can(resource, "configure"), api.Respond(replace, toBody))
	remove := operation("deleteModelPrice", http.MethodDelete, pricePathT, "Delete a model price",
		"Owner and admin.", apierr.NotFound)
	remove.SuccessStatus = http.StatusNoContent
	remove.Destructive = true
	api.Register(a, remove, guard.Can(resource, "configure"), func(ctx context.Context, t guard.Tenant, in *pricePath) (*emptyOutput, error) {
		return &emptyOutput{}, s.Delete(ctx, tenant.From(t), in.ProjectID, in.PriceID)
	})
}
