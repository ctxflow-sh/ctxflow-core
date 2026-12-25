package analytics

import (
	"slices"
	"time"
)

// PromptUse is a prompt that model calls used.
type PromptUse struct {
	Name string `json:"name"`
	// Version is null when the application used its own fallback text.
	Version *int32 `json:"version" nullable:"true"`
}

// promptFilter is a prompt to look for in the model calls: Name "" is no filter, a nil Version is any version.
type promptFilter struct {
	Name    string
	Version *int32
}

// newPromptFilter is the filter of the query values, a version of 0 being none: a version needs a name.
func newPromptFilter(name string, version int32) (promptFilter, error) {
	out := promptFilter{Name: name}
	if version == 0 {
		return out, nil
	}
	if name == "" {
		return out, validationAt("promptVersion", "needs `promptName`")
	}
	out.Version = &version
	return out, nil
}

// promptCallsOfTurn are the model calls of a turn that name a prompt, in call order.
func promptCallsOfTurn(t *DetailTrace, turnSpanID string) []*DetailSpan {
	return spansOfTurn(t, turnSpanID, func(s *DetailSpan) bool { return isModelCallRow(s) && s.PromptName != nil })
}

// promptsOfTurn is each prompt name and version the model calls of a turn used, once, in the order of first use.
func promptsOfTurn(t *DetailTrace, turnSpanID string) []PromptUse {
	type use struct {
		name    string
		version int32 // 0 for the fallback text: a real version starts at 1.
	}
	seen := map[use]bool{}
	out := []PromptUse{}
	for _, s := range promptCallsOfTurn(t, turnSpanID) {
		key := use{name: *s.PromptName}
		if s.PromptVersion != nil {
			key.version = *s.PromptVersion
		}
		if !seen[key] {
			seen[key] = true
			out = append(out, PromptUse{Name: *s.PromptName, Version: s.PromptVersion})
		}
	}
	return out
}

// usedIn reports whether a model call of the turn that started in [from, to) used the prompt of the filter.
func (f promptFilter) usedIn(turn TurnView, from, to time.Time) bool {
	return slices.ContainsFunc(promptCallsOfTurn(turn.Trace, turn.SpanID), func(s *DetailSpan) bool {
		if s.StartedAt == nil || s.StartedAt.Before(from) || !s.StartedAt.Before(to) || *s.PromptName != f.Name {
			return false
		}
		return f.Version == nil || (s.PromptVersion != nil && *s.PromptVersion == *f.Version)
	})
}
