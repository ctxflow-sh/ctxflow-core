package modelprices

import (
	"strings"
	"time"
)

// Source says where a price comes from.
type Source string

// The sources: a price the project set, or a price of the list.
const (
	SourceProject Source = "project_price"
	SourceList    Source = "list_price"
)

// Rates are the prices of the tokens of a model. A nil cache rate means those tokens cost as input.
type Rates struct {
	Input, Output         Rate
	CacheRead, CacheWrite *Rate
}

// Tier is the rates of a long context: of a call with more input tokens than AboveInputTokens.
type Tier struct {
	AboveInputTokens int64
	Rates            Rates
}

// Price is the price of a model from a date on.
type Price struct {
	Source Source
	// ID is that of a price of the project; empty for a list price.
	ID string
	// Provider is normalised (see NormalProvider); empty for a price of any provider.
	Provider string
	Model    string
	// ValidFrom is nil for a price that is valid since ever.
	ValidFrom *time.Time
	Rates     Rates
	// Tiers are the long-context rates of a list price, the lowest first. A price of the project has none.
	Tiers []Tier
	// AboveInputTokens is the tier that Rates are of; nil for the base rates.
	AboveInputTokens *int64
	// CheckedAt is the date of the list of a list price; nil for a price of the project.
	CheckedAt *time.Time
}

// forInput is the price of a call with that many input tokens: with the rates of the last tier it is above.
func (p Price) forInput(tokens int64) Price {
	for _, tier := range p.Tiers {
		if tokens > tier.AboveInputTokens {
			above := tier.AboveInputTokens
			p.Rates, p.AboveInputTokens = tier.Rates, &above
		}
	}
	return p
}

// NormalProvider is a provider as prices and calls are matched by: trimmed and in lower case.
func NormalProvider(provider string) string { return strings.ToLower(strings.TrimSpace(provider)) }

type priceKey struct{ provider, model string }

// Book is the prices that apply to the calls of a project.
type Book struct {
	project map[priceKey][]Price
	// list is the list prices of the server; nil when it has none.
	list *PriceList
}

// NewBook is the book of the prices a project set and of the list prices, nil for none.
func NewBook(project []Price, list *PriceList) Book {
	b := Book{project: map[priceKey][]Price{}, list: list}
	for _, p := range project {
		k := priceKey{p.Provider, p.Model}
		b.project[k] = append(b.project[k], p)
	}
	return b
}

// Find is the price of a call of a provider (normalised) and a model made at a time: of the first level that has a price
// valid then. The levels are, in order, the price of the project for the provider and model, the one of the project for
// the model with any provider, the list price of the provider and model, and the list price of the creator of the model.
func (b Book) Find(provider, model string, at time.Time) (Price, bool) {
	var levels [][]Price
	if provider != "" {
		levels = append(levels, b.project[priceKey{provider, model}])
	}
	levels = append(levels, b.project[priceKey{"", model}])
	if b.list != nil {
		if provider != "" {
			levels = append(levels, b.list.byProvider[priceKey{provider, model}])
		}
		levels = append(levels, b.list.byOwner[model])
	}
	for _, level := range levels {
		if p, ok := validAt(level, at); ok {
			return p, true
		}
	}
	return Price{}, false
}

// validAt is the price with the latest start that is not after at; one with no start is the oldest.
func validAt(prices []Price, at time.Time) (best Price, found bool) {
	for _, p := range prices {
		if p.ValidFrom != nil && p.ValidFrom.After(at) {
			continue
		}
		if !found || startsAfter(p.ValidFrom, best.ValidFrom) {
			best, found = p, true
		}
	}
	return best, found
}

func startsAfter(a, b *time.Time) bool { return a != nil && (b == nil || a.After(*b)) }
