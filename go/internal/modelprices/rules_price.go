package modelprices

import (
	"strings"
	"time"
)

// Source says where a price comes from.
type Source string

// SourceProject is a price the project set.
const SourceProject Source = "project_price"

// Rates are the prices of the tokens of a model. A nil cache rate means those tokens cost as input.
type Rates struct {
	Input, Output         Rate
	CacheRead, CacheWrite *Rate
}

// Price is the price of a model from a date on.
type Price struct {
	Source Source
	ID     string
	// Provider is normalised (see NormalProvider); empty for a price of any provider.
	Provider string
	Model    string
	// ValidFrom is nil for a price that is valid since ever.
	ValidFrom *time.Time
	Rates     Rates
}

// NormalProvider is a provider as prices and calls are matched by: trimmed and in lower case.
func NormalProvider(provider string) string { return strings.ToLower(strings.TrimSpace(provider)) }

type priceKey struct{ provider, model string }

// Book is the prices that apply to the calls of a project.
type Book struct{ project map[priceKey][]Price }

// NewBook is the book of the prices a project set.
func NewBook(project []Price) Book {
	b := Book{project: map[priceKey][]Price{}}
	for _, p := range project {
		k := priceKey{p.Provider, p.Model}
		b.project[k] = append(b.project[k], p)
	}
	return b
}

// Find is the price of a call of a provider (normalised) and a model made at a time: of the first level that has a price
// valid then. The levels are, in order, the price of the provider and model, then the one of the model with any
// provider.
func (b Book) Find(provider, model string, at time.Time) (Price, bool) {
	levels := [][]Price{b.project[priceKey{provider, model}]}
	if provider != "" {
		levels = append(levels, b.project[priceKey{"", model}])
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
