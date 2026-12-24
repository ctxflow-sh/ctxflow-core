package analytics

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/modelprices"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// TurnSummary is a turn as the lists show it.
type TurnSummary struct {
	TurnFields
	Cost api.Nullable[Cost] `json:"cost"`
}

// TurnPage is one page of the turns of a conversation.
type TurnPage struct {
	Items      []TurnSummary `json:"items"`
	NextCursor *string       `json:"nextCursor" nullable:"true" minLength:"1"`
}

// Cost is what the LLM calls of a turn, or of the turns of a conversation, cost. It is an estimate from the tokens of each call and the prices of the
// project; amounts are decimal strings.
type Cost struct {
	Status string `json:"status" enum:"available,partial,unavailable" doc:"available: every call has a cost. partial: some have. unavailable: none has."`
	// Amount is null when unavailable.
	Amount      *string  `json:"amount" nullable:"true" doc:"Sum of the calls that have a cost; null when none has one."`
	Currency    string   `json:"currency" enum:"USD"`
	PricedCalls int      `json:"pricedCalls"`
	TotalCalls  int      `json:"totalCalls"`
	Reasons     []string `json:"reasons" enum:"no_tokens,no_model,no_price,inconsistent_tokens,several_models" doc:"Why calls have no cost, each reason once; empty when available."`
}

// CostDetail is a Cost with its calculation.
type CostDetail struct {
	Cost
	Lines []CostLine `json:"lines" doc:"The calls by provider, model, applied price and reason: the priced ones first, the highest amount first, then the others by model, provider and reason."`
}

// CostLine is the calls of a turn that are priced alike.
type CostLine struct {
	Provider         *string                 `json:"provider" nullable:"true"`
	Model            *string                 `json:"model" nullable:"true"`
	Calls            int                     `json:"calls"`
	TokensIn         int64                   `json:"tokensIn" doc:"Input tokens, the cache tokens included."`
	TokensOut        int64                   `json:"tokensOut"`
	TokensCacheRead  int64                   `json:"tokensCacheRead"`
	TokensCacheWrite int64                   `json:"tokensCacheWrite"`
	Amount           *string                 `json:"amount" nullable:"true"`
	Reason           *string                 `json:"reason" nullable:"true" enum:"no_tokens,no_model,no_price,inconsistent_tokens,several_models"`
	Price            api.Nullable[CostPrice] `json:"price"`
}

// CostPrice is the price applied to the calls of a line, in USD per 1M tokens.
type CostPrice struct {
	Source        string  `json:"source" enum:"project_price"`
	ID            *string `json:"id" nullable:"true"`
	Provider      *string `json:"provider" nullable:"true" doc:"The provider the price belongs to; null for a price of any provider."`
	ValidFrom     *string `json:"validFrom" nullable:"true" format:"date-time"`
	InputUSD      string  `json:"inputUsd"`
	OutputUSD     string  `json:"outputUsd"`
	CacheReadUSD  *string `json:"cacheReadUsd" nullable:"true" doc:"Null when those tokens cost as input."`
	CacheWriteUSD *string `json:"cacheWriteUsd" nullable:"true" doc:"Null when those tokens cost as input."`
	// AboveInputTokens and CheckedAt are null for a price of the project.
	AboveInputTokens *int64  `json:"aboveInputTokens" nullable:"true" doc:"The long-context tier that applied; null for none."`
	CheckedAt        *string `json:"checkedAt" nullable:"true" format:"date-time" doc:"Date of the price list; null for a price of the project."`
}

func turnSummaryBody(t TurnRow) TurnSummary {
	return TurnSummary{TurnFields: t.TurnFields, Cost: costBody(t.Cost)}
}

func turnPageBody(p TurnRows) TurnPage {
	return TurnPage{Items: slicesx.Map(p.Items, turnSummaryBody), NextCursor: p.NextCursor}
}

func costOf(c modelprices.Cost) Cost {
	return Cost{
		Status: string(c.Status), Amount: amountText(c.Amount), Currency: modelprices.Currency, PricedCalls: c.PricedCalls,
		TotalCalls: c.TotalCalls, Reasons: slicesx.Map(c.Reasons, func(r modelprices.Reason) string { return string(r) }),
	}
}

func costBody(c *modelprices.Cost) api.Nullable[Cost] {
	if c == nil {
		return api.Nullable[Cost]{}
	}
	return api.Some(costOf(*c))
}

func costDetailBody(c *modelprices.Cost) api.Nullable[CostDetail] {
	if c == nil {
		return api.Nullable[CostDetail]{}
	}
	return api.Some(CostDetail{Cost: costOf(*c), Lines: slicesx.Map(c.Lines, costLineBody)})
}

func costLineBody(l modelprices.Line) CostLine {
	out := CostLine{
		Provider: textOrNull(l.Provider), Model: textOrNull(l.Model), Calls: l.Calls, TokensIn: l.TokensIn,
		TokensOut: l.TokensOut, TokensCacheRead: l.TokensCacheRead, TokensCacheWrite: l.TokensCacheWrite,
		Amount: amountText(l.Amount), Reason: textOrNull(string(l.Reason)),
	}
	if p := l.Price; p != nil {
		id := p.ID
		out.Price = api.Some(CostPrice{
			Source: string(p.Source), ID: &id, Provider: textOrNull(p.Provider), ValidFrom: wire.ISOPtr(p.ValidFrom),
			InputUSD: p.Rates.Input.String(), OutputUSD: p.Rates.Output.String(),
			CacheReadUSD: rateText(p.Rates.CacheRead), CacheWriteUSD: rateText(p.Rates.CacheWrite),
		})
	}
	return out
}

func amountText(a *modelprices.Amount) *string {
	if a == nil {
		return nil
	}
	text := a.String()
	return &text
}

func rateText(r *modelprices.Rate) *string {
	if r == nil {
		return nil
	}
	text := r.String()
	return &text
}

func textOrNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
