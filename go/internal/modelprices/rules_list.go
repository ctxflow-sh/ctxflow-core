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

// The dates of a list, in Unix seconds: those of the years 1 to 9999 in UTC, the ones a date-time of the API can hold.
const (
	minListDate = -62135596800
	maxListDate = 253402300799
)

// maxClockSkew is how far ahead of the clock of this server the date of a list may be.
const maxClockSkew = 24 * time.Hour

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
	checkedAt, err := listCheckedAt(int64(list.CheckedAt))
	if err != nil {
		return nil, err
	}
	if len(list.Prices) == 0 {
		return nil, errors.New("the price list is empty")
	}
	out := &PriceList{
		CheckedAt: checkedAt, entries: make([]Price, 0, len(list.Prices)),
		byProvider: map[priceKey][]Price{}, byOwner: map[string][]Price{},
	}
	seen := make(map[datedKey]bool, len(list.Prices))
	creators := creators{}
	for i, raw := range list.Prices {
		p, err := listPrice(raw)
		if err != nil {
			return nil, fmt.Errorf("price %d of the list: %w", i, err)
		}
		p.CheckedAt = &out.CheckedAt
		key := datedKeyOf(p.Provider, p.Model, raw.ValidFrom)
		if seen[key] {
			return nil, fmt.Errorf("price %d of the list repeats a provider, model and date", i)
		}
		seen[key] = true
		out.entries = append(out.entries, p)
		at := priceKey{p.Provider, p.Model}
		out.byProvider[at] = append(out.byProvider[at], p)
		if raw.ModelOwner {
			if !creators.claim(p.Model, p.Provider) {
				return nil, fmt.Errorf("price %d of the list names a second creator of its model", i)
			}
			out.byOwner[p.Model] = append(out.byOwner[p.Model], p)
		}
	}
	slices.SortStableFunc(out.entries, compareListPrices)
	return out, nil
}

// datedKey tells apart the prices of a list, of which no two may share a provider, a model and a start date.
type datedKey struct {
	provider, model string
	from            int
	hasFrom         bool
}

func datedKeyOf(provider, model string, from *int) datedKey {
	if from == nil {
		return datedKey{provider: provider, model: model}
	}
	return datedKey{provider: provider, model: model, from: *from, hasFrom: true}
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
		at, err := listDate(int64(*raw.ValidFrom))
		if err != nil {
			return Price{}, err
		}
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

// listCheckedAt reads the date of the whole list, which may not be ahead of this server by more than maxClockSkew.
func listCheckedAt(seconds int64) (time.Time, error) {
	at, err := listDate(seconds)
	if err != nil {
		return time.Time{}, fmt.Errorf("the date of the price list: %w", err)
	}
	if time.Until(at) > maxClockSkew {
		return time.Time{}, errors.New("the date of the price list is in the future")
	}
	return at, nil
}

// creators is the provider that the list names as the creator of each model.
type creators map[string]string

// claim names provider as the creator of model; false when the list already named another one.
func (c creators) claim(model, provider string) bool {
	if other, ok := c[model]; ok && other != provider {
		return false
	}
	c[model] = provider
	return true
}

// listDate reads a date of the list. The bounds are checked on the number: time.Unix wraps around far from them.
func listDate(seconds int64) (time.Time, error) {
	if seconds < minListDate || seconds > maxListDate {
		return time.Time{}, errors.New("a date is outside the years 1 to 9999")
	}
	return time.Unix(seconds, 0).UTC(), nil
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
