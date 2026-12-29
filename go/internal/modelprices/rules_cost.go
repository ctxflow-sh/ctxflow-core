package modelprices

import (
	"cmp"
	"slices"
	"time"
)

// Status says how much of a cost is known.
type Status string

// The statuses: every call has a cost, some do, or none does.
const (
	StatusAvailable   Status = "available"
	StatusPartial     Status = "partial"
	StatusUnavailable Status = "unavailable"
)

// Reason is why a call has no cost.
type Reason string

// The reasons, in the order in which they are listed and checked.
const (
	ReasonNoTokens Reason = "no_tokens"
	ReasonNoModel  Reason = "no_model"
	ReasonNoPrice  Reason = "no_price"
	// ReasonPriceListUnavailable is a call with no price of the project on a server that has no list prices.
	ReasonPriceListUnavailable Reason = "price_list_unavailable"
	ReasonInconsistentTokens   Reason = "inconsistent_tokens"
	ReasonSeveralModels        Reason = "several_models"
)

var reasonOrder = []Reason{
	ReasonNoTokens, ReasonNoModel, ReasonNoPrice, ReasonPriceListUnavailable,
	ReasonInconsistentTokens, ReasonSeveralModels,
}

// Currency is the currency of every price and amount.
const Currency = "USD"

// Call is what one LLM call says about itself. In already counts the cache tokens and Out the reasoning ones.
type Call struct {
	Provider, Model string
	// At is when the call was made: its start, else when it was received.
	At                             time.Time
	In, Out, CacheRead, CacheWrite *int64
}

func (c Call) hasTokens() bool { return c.In != nil || c.Out != nil }

// Turn is the usage of one turn.
type Turn struct {
	// Calls are the LLM calls that the turn counts for its tokens, each logical call once.
	Calls []Call
	// Own is what the span of the turn itself says, with the model of the turn: it prices the turn when no counted call
	// has tokens.
	Own Call
}

// Line is the calls of a turn that share a provider, a model, the price applied to them and the reason they have none.
type Line struct {
	Provider, Model string
	Calls           int
	// TokensIn includes the cache tokens.
	TokensIn, TokensOut, TokensCacheRead, TokensCacheWrite int64
	// Amount and Price are nil when Reason is set.
	Amount *Amount
	Reason Reason
	Price  *Price
}

// Cost is the cost of a turn, or of several turns added up.
type Cost struct {
	Status Status
	// Amount is the sum of the calls that have a cost; nil when none has one.
	Amount                  *Amount
	PricedCalls, TotalCalls int
	// Reasons are each reason once, in order; empty when every call has a cost.
	Reasons []Reason
	// Lines are the priced ones first, the highest amount first, then the others by model, provider and reason. A sum of
	// turns has none.
	Lines []Line
}

// pricedCall is one call to price: what it says, and a reason that holds whatever its price is.
type pricedCall struct {
	Call
	refused Reason
}

// CostOf is the cost of a turn with the prices of book; nil when the turn has no LLM call and no tokens of its own.
func CostOf(t Turn, book Book) *Cost {
	calls := callsToPrice(t)
	if len(calls) == 0 {
		return nil
	}
	lines := newLines()
	for _, c := range calls {
		lines.add(c, book)
	}
	return lines.cost()
}

// Total adds up the costs of turns, without lines. A nil cost is a turn with no LLM call and adds nothing; the total is
// nil when every one is.
func Total(costs []*Cost) *Cost {
	var out *Cost
	var sum Amount
	found := map[Reason]bool{}
	for _, c := range costs {
		if c == nil {
			continue
		}
		if out == nil {
			out = &Cost{}
		}
		out.PricedCalls += c.PricedCalls
		out.TotalCalls += c.TotalCalls
		if c.Amount != nil {
			sum.plus(*c.Amount)
		}
		for _, r := range c.Reasons {
			found[r] = true
		}
	}
	if out != nil {
		out.settle(sum, func(r Reason) bool { return found[r] })
	}
	return out
}

// settle sets what follows from the counts of calls: the status, the amount (sum, when some call has a cost) and the
// reasons, those that hasReason knows, in order.
func (c *Cost) settle(sum Amount, hasReason func(Reason) bool) {
	c.Reasons = []Reason{}
	for _, r := range reasonOrder {
		if hasReason(r) {
			c.Reasons = append(c.Reasons, r)
		}
	}
	switch c.PricedCalls {
	case 0:
		c.Status = StatusUnavailable
	case c.TotalCalls:
		c.Status, c.Amount = StatusAvailable, &sum
	default:
		c.Status, c.Amount = StatusPartial, &sum
	}
}

// callsToPrice are the counted calls; or the turn as one call with its own tokens, when no counted call has any.
func callsToPrice(t Turn) []pricedCall {
	if slices.ContainsFunc(t.Calls, Call.hasTokens) || !t.Own.hasTokens() {
		out := make([]pricedCall, len(t.Calls))
		for i, c := range t.Calls {
			out[i] = pricedCall{Call: c}
		}
		return out
	}
	own := pricedCall{Call: t.Own}
	if severalModels(t.Calls) {
		own.Model, own.refused = "", ReasonSeveralModels
	}
	return []pricedCall{own}
}

func severalModels(calls []Call) bool {
	first := ""
	for _, c := range calls {
		switch {
		case c.Model == "" || c.Model == first:
		case first == "":
			first = c.Model
		default:
			return true
		}
	}
	return false
}

type lineKey struct {
	provider, model string
	price           appliedPrice
	reason          Reason
}

// appliedPrice tells the prices applied to the calls of a turn apart.
type appliedPrice struct {
	source           Source
	id, provider     string
	validFrom        int64
	hasValidFrom     bool
	aboveInputTokens int64
}

func identityOf(p Price) appliedPrice {
	out := appliedPrice{source: p.Source, id: p.ID, provider: p.Provider}
	if p.ValidFrom != nil {
		out.validFrom, out.hasValidFrom = p.ValidFrom.UnixNano(), true
	}
	if p.AboveInputTokens != nil {
		out.aboveInputTokens = *p.AboveInputTokens
	}
	return out
}

// costLines collects the lines of a turn in the order of their first call.
type costLines struct {
	byKey map[lineKey]*Line
	order []*Line
}

func newLines() *costLines { return &costLines{byKey: map[lineKey]*Line{}} }

// add prices one call and adds it to its line.
func (l *costLines) add(c pricedCall, book Book) {
	provider := NormalProvider(c.Provider)
	in, out, read, write := value(c.In), value(c.Out), value(c.CacheRead), value(c.CacheWrite)
	price, reason := priceOf(c, provider, book, read > in || write > in-read)
	key := lineKey{provider: provider, model: c.Model, reason: reason}
	if price != nil {
		key.price = identityOf(*price)
	}
	line := l.byKey[key]
	if line == nil {
		line = &Line{Provider: provider, Model: c.Model, Reason: reason, Price: price}
		if price != nil {
			line.Amount = &Amount{}
		}
		l.byKey[key], l.order = line, append(l.order, line)
	}
	line.Calls++
	line.TokensIn += in
	line.TokensOut += out
	line.TokensCacheRead += read
	line.TokensCacheWrite += write
	if price != nil {
		r := price.Rates
		line.Amount.add(in-read-write, r.Input)
		line.Amount.add(read, orElse(r.CacheRead, r.Input))
		line.Amount.add(write, orElse(r.CacheWrite, r.Input))
		line.Amount.add(out, r.Output)
	}
}

// priceOf is the price of a call, or the reason it has no cost. overCached says that its cache tokens are more than its
// input tokens.
func priceOf(c pricedCall, provider string, book Book, overCached bool) (*Price, Reason) {
	switch {
	case c.refused != "":
		return nil, c.refused
	case !c.hasTokens():
		return nil, ReasonNoTokens
	case c.Model == "":
		return nil, ReasonNoModel
	}
	price, ok := book.Find(provider, c.Model, c.At)
	switch {
	case !ok && book.list == nil:
		return nil, ReasonPriceListUnavailable
	case !ok:
		return nil, ReasonNoPrice
	case overCached:
		return nil, ReasonInconsistentTokens
	}
	price = price.forInput(value(c.In))
	return &price, ""
}

// cost sums the lines and puts them in their order.
func (l *costLines) cost() *Cost {
	out := &Cost{Lines: make([]Line, len(l.order))}
	var total Amount
	for i, line := range l.order {
		out.Lines[i] = *line
		out.TotalCalls += line.Calls
		if line.Amount != nil {
			out.PricedCalls += line.Calls
			total.plus(*line.Amount)
		}
	}
	out.settle(total, func(r Reason) bool {
		return slices.ContainsFunc(out.Lines, func(line Line) bool { return line.Reason == r })
	})
	slices.SortStableFunc(out.Lines, compareLines)
	return out
}

func compareLines(a, b Line) int {
	switch {
	case a.Amount != nil && b.Amount != nil:
		return b.Amount.Cmp(*a.Amount)
	case a.Amount != nil:
		return -1
	case b.Amount != nil:
		return 1
	}
	// An empty model or provider, shown as null, sorts first.
	return cmp.Or(
		cmp.Compare(a.Model, b.Model),
		cmp.Compare(a.Provider, b.Provider),
		cmp.Compare(slices.Index(reasonOrder, a.Reason), slices.Index(reasonOrder, b.Reason)),
	)
}

func value(n *int64) int64 {
	if n == nil {
		return 0
	}
	return *n
}

func orElse(rate *Rate, fallback Rate) Rate {
	if rate == nil {
		return fallback
	}
	return *rate
}
