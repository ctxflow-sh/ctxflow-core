package analytics

import "github.com/ctxflow-sh/ctxflow-core/go/internal/modelprices"

// costOfTurn is what the LLM calls of a turn cost with the prices of book: the calls the turn counts for its tokens; nil
// when it has none and its span has no tokens.
func costOfTurn(v TurnView, book modelprices.Book) *modelprices.Cost {
	var turn modelprices.Turn
	providers := map[string]bool{}
	counted := map[string]bool{}
	for _, id := range v.Turn.CountedLlmSpanIDs {
		counted[id] = true
	}
	for _, id := range v.Turn.CountedLlmSpanIDs {
		if s := v.Trace.ByID[id]; s != nil && !repeatsParent(s, counted) {
			call := callOfSpan(s)
			turn.Calls = append(turn.Calls, call)
			providers[modelprices.NormalProvider(call.Provider)] = true
		}
	}
	if s := v.Trace.ByID[v.Turn.TurnSpanID]; s != nil {
		turn.Own = callOfSpan(s)
		if v.Turn.Model != nil {
			turn.Own.Model = *v.Turn.Model
		}
		// A turn span that names no provider has the one of its calls, when they agree.
		if turn.Own.Provider == "" && len(providers) == 1 {
			for provider := range providers {
				turn.Own.Provider = provider
			}
		}
	}
	return modelprices.CostOf(turn, book)
}

// repeatsParent says that s describes the logical call of its parent: it has no tokens and its parent is a counted call.
func repeatsParent(s *DetailSpan, counted map[string]bool) bool {
	return s.LlmTokensIn == nil && s.LlmTokensOut == nil && s.ParentSpanID != nil && counted[*s.ParentSpanID]
}

// costOfConversation is what the turns of a conversation cost together: every one of them, whatever page is shown; nil
// when no turn has a cost.
func costOfConversation(turns []TurnView, book modelprices.Book) *modelprices.Cost {
	costs := make([]*modelprices.Cost, len(turns))
	for i, v := range turns {
		costs[i] = costOfTurn(v, book)
	}
	return modelprices.Total(costs)
}

// callOfSpan is an LLM span as the cost rules read it.
func callOfSpan(s *DetailSpan) modelprices.Call {
	call := modelprices.Call{
		At: s.ReceivedAt, In: s.LlmTokensIn, Out: s.LlmTokensOut, CacheRead: s.LlmTokensCacheRead,
		CacheWrite: s.LlmTokensCacheWrite,
	}
	if s.StartedAt != nil {
		call.At = *s.StartedAt
	}
	if s.LlmProvider != nil {
		call.Provider = *s.LlmProvider
	}
	if s.LlmModel != nil {
		call.Model = *s.LlmModel
	}
	return call
}
