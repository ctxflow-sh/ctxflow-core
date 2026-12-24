package modelprices

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/hub/hubapi"
)

// PriceList is the list prices of the models, as the hub publishes them. It does not change once built.
type PriceList struct {
	// CheckedAt is when the prices of the list were last checked against their sources.
	CheckedAt time.Time

	entries    []Price // by model, provider and start date
	byProvider map[priceKey][]Price
	byOwner    map[string][]Price // the prices of the provider that created the model
}

// Len is how many prices the list has.
func (l *PriceList) Len() int { return len(l.entries) }

// ParsePriceList reads the body of an answer of the hub with the list prices. The list is refused as a whole when any
// of it is not valid.
func ParsePriceList(body []byte) (*PriceList, error) {
	var list hubapi.ModelPriceList
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("decode the price list: %w", err)
	}
	if list.CheckedAt <= 0 {
		return nil, errors.New("the price list has no date")
	}
	if len(list.Prices) == 0 {
		return nil, errors.New("the price list is empty")
	}
	out := &PriceList{
		CheckedAt: time.Unix(int64(list.CheckedAt), 0).UTC(), entries: make([]Price, 0, len(list.Prices)),
		byProvider: map[priceKey][]Price{}, byOwner: map[string][]Price{},
	}
	type dated struct {
		provider, model string
		from            int
		hasFrom         bool
	}
	seen := make(map[dated]bool, len(list.Prices))
	for i, raw := range list.Prices {
		p, err := listPrice(raw)
		if err != nil {
			return nil, fmt.Errorf("price %d of the list: %w", i, err)
		}
		p.CheckedAt = &out.CheckedAt
		key := dated{provider: p.Provider, model: p.Model}
		if raw.ValidFrom != nil {
			key.from, key.hasFrom = *raw.ValidFrom, true
		}
		if seen[key] {
			return nil, fmt.Errorf("price %d of the list repeats a provider, model and date", i)
		}
		seen[key] = true
		out.entries = append(out.entries, p)
		at := priceKey{p.Provider, p.Model}
		out.byProvider[at] = append(out.byProvider[at], p)
		if raw.ModelOwner {
			out.byOwner[p.Model] = append(out.byOwner[p.Model], p)
		}
	}
	slices.SortStableFunc(out.entries, compareListPrices)
	return out, nil
}

func compareListPrices(a, b Price) int {
	if c := cmp.Or(cmp.Compare(a.Model, b.Model), cmp.Compare(a.Provider, b.Provider)); c != 0 {
		return c
	}
	switch {
	case startsAfter(a.ValidFrom, b.ValidFrom):
		return 1
	case startsAfter(b.ValidFrom, a.ValidFrom):
		return -1
	}
	return 0
}

// listPrice checks and converts one price of the list.
func listPrice(raw hubapi.ModelPrice) (Price, error) {
	p := Price{Source: SourceList, Provider: NormalProvider(raw.Provider), Model: raw.Model}
	if p.Provider == "" || p.Model == "" {
		return Price{}, errors.New("no provider or model")
	}
	if raw.ValidFrom != nil {
		at := time.Unix(int64(*raw.ValidFrom), 0).UTC()
		p.ValidFrom = &at
	}
	var err error
	if p.Rates, err = listRates(raw.InputUsd, raw.OutputUsd, raw.CacheReadUsd, raw.CacheWriteUsd); err != nil {
		return Price{}, err
	}
	below := int64(0)
	for _, t := range raw.Tiers {
		tier := Tier{AboveInputTokens: int64(t.AboveInputTokens)}
		if tier.AboveInputTokens <= below {
			return Price{}, errors.New("the tiers are not in ascending order")
		}
		below = tier.AboveInputTokens
		if tier.Rates, err = listRates(t.InputUsd, t.OutputUsd, t.CacheReadUsd, t.CacheWriteUsd); err != nil {
			return Price{}, err
		}
		p.Tiers = append(p.Tiers, tier)
	}
	return p, nil
}

func listRates(input, output string, cacheRead, cacheWrite *string) (Rates, error) {
	valid := true
	rate := func(text string) Rate {
		r, ok := ParseRate(text)
		valid = valid && ok
		return r
	}
	optional := func(text *string) *Rate {
		if text == nil {
			return nil
		}
		r := rate(*text)
		return &r
	}
	out := Rates{Input: rate(input), Output: rate(output), CacheRead: optional(cacheRead), CacheWrite: optional(cacheWrite)}
	if !valid {
		return Rates{}, errors.New("a price is not a decimal of at most 6 decimals")
	}
	return out, nil
}

// ListStatus says whether the server has list prices.
type ListStatus string

// The statuses of the list prices.
const (
	ListAvailable   ListStatus = "available"
	ListUnavailable ListStatus = "unavailable"
)

// ListPage is the part of the list prices that a search asked for.
type ListPage struct {
	Status ListStatus
	// CheckedAt is nil with no list.
	CheckedAt *time.Time
	// Stale says that the list is older than the refresh period and the last try to refresh it failed.
	Stale bool
	// Total counts the matches, Items are the first of them.
	Total int
	Items []Price
}

// search returns at most limit prices whose model or provider holds query, whatever its case.
func (l *PriceList) search(query string, limit int) ListPage {
	query = strings.ToLower(query)
	out := ListPage{Status: ListAvailable, CheckedAt: &l.CheckedAt, Items: []Price{}}
	for _, p := range l.entries {
		if !strings.Contains(strings.ToLower(p.Model), query) && !strings.Contains(p.Provider, query) {
			continue
		}
		out.Total++
		if len(out.Items) < limit {
			out.Items = append(out.Items, p)
		}
	}
	return out
}
