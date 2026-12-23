package analytics

import (
	"maps"
	"slices"
	"strings"
)

// What a decoded value says about itself: that it is a chat format for certain, and that it holds reasoning. Pure.

// holds is whether any object of the value, at any depth, matches.
func holds(v any, matches func(map[string]any) bool) bool {
	switch v := v.(type) {
	case []any:
		return slices.ContainsFunc(v, func(item any) bool { return holds(item, matches) })
	case map[string]any:
		return matches(v) || slices.ContainsFunc(slices.Collect(maps.Values(v)), func(item any) bool { return holds(item, matches) })
	}
	return false
}

// isReasoning is whether an object is, or carries, the reasoning of a model.
func isReasoning(o map[string]any) bool {
	kind := partKind(o)
	switch {
	case kind == "reasoning" || kind == "thinking" || kind == "redacted_thinking" || strings.HasPrefix(kind, "reasoning."):
		return true
	case o["thought"] == true:
		return true
	}
	written := func(key string) bool { text, _ := o[key].(string); return text != "" }
	details, _ := o["reasoning_details"].([]any)
	return written("reasoning_content") || len(details) > 0 || (o["role"] != nil && written("reasoning"))
}

// isFormatMark is whether an object is one only a known chat format writes, or carries reasoning.
func isFormatMark(o map[string]any) bool {
	has := func(key string) bool { return o[key] != nil }
	switch {
	case o["object"] == "chat.completion" || o["object"] == "response":
		return true
	case o["type"] == "message" && has("role"), o["type"] == "LLMResult", o["type"] == "ChatGeneration":
		return true
	case has("current_agent_name") && has("response"):
		return true
	case typeRole(o) != "":
		return true
	}
	return isReasoning(o)
}

// typeRole is the role of a message that names it with `type`, as LangChain dumps one; empty for any other object.
func typeRole(o map[string]any) string {
	kind, _ := o["type"].(string)
	switch kind {
	case "human", "ai", "system", "tool":
		if o["additional_kwargs"] != nil || o["response_metadata"] != nil {
			return kind
		}
	case "AIMessageChunk":
		return "ai"
	}
	return ""
}
