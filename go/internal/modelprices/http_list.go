package modelprices

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// ModelPriceListBody is the part of the list prices that a search asked for.
type ModelPriceListBody struct {
	Status string `json:"status" enum:"available,unavailable" doc:"unavailable: the server has no price list."`
	// CheckedAt is null with no list.
	CheckedAt *string              `json:"checkedAt" nullable:"true" format:"date-time" doc:"Date of the list; null with no list."`
	Stale     bool                 `json:"stale" doc:"The list is older than the refresh period and the last try to refresh it failed."`
	Total     int                  `json:"total" doc:"Prices that match, the ones over the limit included."`
	Items     []ListModelPriceBody `json:"items"`
}

// RateFields are the rates of a price as the API writes them: decimal strings in USD per 1M tokens.
type RateFields struct {
	InputUSD      string  `json:"inputUsd"`
	OutputUSD     string  `json:"outputUsd"`
	CacheReadUSD  *string `json:"cacheReadUsd" nullable:"true" doc:"Null when those tokens cost as input."`
	CacheWriteUSD *string `json:"cacheWriteUsd" nullable:"true" doc:"Null when those tokens cost as input."`
}

// RateFieldsOf is r as the API writes it.
func RateFieldsOf(r Rates) RateFields {
	return RateFields{
		InputUSD: r.Input.String(), OutputUSD: r.Output.String(), CacheReadUSD: ptrx.Text(r.CacheRead),
		CacheWriteUSD: ptrx.Text(r.CacheWrite),
	}
}

// ListModelPriceBody is a price of the list.
type ListModelPriceBody struct {
	Provider  string  `json:"provider"`
	Model     string  `json:"model"`
	ValidFrom *string `json:"validFrom" nullable:"true" format:"date-time"`
	RateFields
	Tiers []ListPriceTierBody `json:"tiers" doc:"Long-context prices, the lowest first."`
}

// ListPriceTierBody prices a whole call with more input tokens than AboveInputTokens.
type ListPriceTierBody struct {
	AboveInputTokens int64 `json:"aboveInputTokens"`
	RateFields
}

func toListPriceBody(p Price) ListModelPriceBody {
	return ListModelPriceBody{
		Provider: p.Provider, Model: p.Model, ValidFrom: wire.ISOPtr(p.ValidFrom), RateFields: RateFieldsOf(p.Rates),
		Tiers: slicesx.Map(p.Tiers, func(t Tier) ListPriceTierBody {
			return ListPriceTierBody{AboveInputTokens: t.AboveInputTokens, RateFields: RateFieldsOf(t.Rates)}
		}),
	}
}

type (
	priceListInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		Query     string `query:"q" doc:"Part of the model or of the provider, whatever its case."`
		Limit     int    `query:"limit" minimum:"1" maximum:"500" default:"100" doc:"Prices to return."`
	}
	priceListOutput struct{ Body ModelPriceListBody }
)

func registerList(a *api.API, s *Service) {
	api.Register(a, operation("listModelPriceDefaults", http.MethodGet, "/projects/{projectId}/model-price-list", "List prices of the models",
		"The price list the server has, by model, provider and start date, in USD per 1M tokens. A price of the project "+
			"comes before the list.", apierr.NotFound),
		guard.Can(resource, "read"), func(ctx context.Context, t guard.Tenant, in *priceListInput) (*priceListOutput, error) {
			page, err := s.ListPrices(ctx, tenant.From(t), in.ProjectID, in.Query, in.Limit)
			if err != nil {
				return nil, err
			}
			return &priceListOutput{Body: ModelPriceListBody{
				Status: string(page.Status), CheckedAt: wire.ISOPtr(page.CheckedAt), Stale: page.Stale, Total: page.Total,
				Items: slicesx.Map(page.Items, toListPriceBody),
			}}, nil
		})
}
