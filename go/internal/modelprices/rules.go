// Package modelprices is the prices of the models and the cost of LLM calls: what a customer pays per 1M tokens of a
// model, from a date on (the prices a project sets), the list prices of the server, and the pure rules that price a call
// with them. No amount is stored: a cost is computed when it is read.
package modelprices

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

const (
	maxModelLength    = 200
	maxProviderLength = 100
)

// The messages of the errors of the prices.
const (
	priceNotFoundMessage = "Model price not found"
	priceTakenMessage    = "A price with this provider, model and start date already exists"

	priceInvalid     = "Enter a price of at most 1000000 with at most 6 decimals"
	validFromInvalid = "Enter an ISO date and time"
	validFromOutside = "Enter a date from year 1 to year 9999 in UTC"
	hasNulCharacter  = "The text may not contain the null character"
)

// PriceInput is a price as a client writes it.
type PriceInput struct {
	Provider, ValidFrom         *string
	Model                       string
	InputUSD, OutputUSD         string
	CacheReadUSD, CacheWriteUSD *string
}

// parsePrice checks and cleans a price a client wrote. The error is VALIDATION with one issue per field that fails.
func parsePrice(in PriceInput) (Price, error) {
	var issues []apierr.ValidationIssue
	report := func(field, message string) {
		issues = append(issues, apierr.ValidationIssue{Path: []any{field}, Message: message})
	}
	text := func(field, value string, minLength, maxLength int) string {
		value = strings.TrimSpace(value)
		switch n := utf8.RuneCountInString(value); {
		case n < minLength:
			report(field, "expected length >= "+strconv.Itoa(minLength))
		case n > maxLength:
			report(field, "expected length <= "+strconv.Itoa(maxLength))
		case strings.ContainsRune(value, 0):
			report(field, hasNulCharacter)
		}
		return value
	}
	rate := func(field, value string) Rate {
		r, ok := ParseRate(value)
		if !ok {
			report(field, priceInvalid)
		}
		return r
	}
	optionalRate := func(field string, value *string) *Rate {
		if value == nil {
			return nil
		}
		r := rate(field, *value)
		return &r
	}
	out := Price{Source: SourceProject, Model: text("model", in.Model, 1, maxModelLength)}
	if in.Provider != nil {
		out.Provider = NormalProvider(text("provider", *in.Provider, 0, maxProviderLength))
	}
	if in.ValidFrom != nil {
		at, err := time.Parse(time.RFC3339Nano, *in.ValidFrom)
		if err != nil {
			report("validFrom", validFromInvalid)
		}
		// The precision of the dates of the API.
		at = at.UTC().Truncate(time.Millisecond)
		// An offset can move a date out of the years that the API can write back.
		if year := at.Year(); year < 1 || year > 9999 {
			report("validFrom", validFromOutside)
		}
		out.ValidFrom = &at
	}
	out.Rates = Rates{
		Input: rate("inputUsd", in.InputUSD), Output: rate("outputUsd", in.OutputUSD),
		CacheRead: optionalRate("cacheReadUsd", in.CacheReadUSD), CacheWrite: optionalRate("cacheWriteUsd", in.CacheWriteUSD),
	}
	if len(issues) > 0 {
		return Price{}, apierr.NewValidation(issues)
	}
	return out, nil
}
