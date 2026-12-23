package analytics

import "slices"

// The roots that are a known format for certain: each is told by fields it always has together. Pure.

// isEnvelope is whether the root of a value is one.
func isEnvelope(v any) bool {
	if list, ok := v.([]any); ok {
		return everyObject(list, isDumpedMessage)
	}
	o, ok := v.(map[string]any)
	if !ok {
		return false
	}
	switch {
	case o["object"] == "chat.completion": // OpenAI and the servers that speak its chat API.
		choices, _ := o["choices"].([]any)
		return everyObject(choices, func(c map[string]any) bool { return isObject(c["message"]) })
	case o["object"] == "response": // OpenAI Responses.
		return isList(o["output"])
	case o["type"] == "message": // Anthropic Messages.
		content, _ := o["content"].([]any)
		return o["role"] != nil && o["model"] != nil && everyObject(content, func(p map[string]any) bool { return partKind(p) != "" })
	case o["type"] == "LLMResult": // LangChain.
		return isList(o["generations"])
	case o["current_agent_name"] != nil: // LlamaIndex AgentOutput.
		response, _ := o["response"].(map[string]any)
		return isDumpedMessage(response)
	case o["candidates"] != nil: // Gemini.
		candidates, _ := o["candidates"].([]any)
		return everyObject(candidates, func(c map[string]any) bool {
			content, _ := c["content"].(map[string]any)
			return isList(content["parts"])
		})
	}
	if message, ok := o["message"].(map[string]any); ok { // LlamaIndex ChatResponse.
		_, raw := o["raw"]
		_, delta := o["delta"]
		return raw && delta && isDumpedMessage(message)
	}
	// A state of LangGraph.
	messages, _ := o["messages"].([]any)
	return everyObject(messages, isDumpedMessage) || isDumpedMessage(o)
}

// isDumpedMessage is whether an object is a message as LlamaIndex or LangChain dump it.
func isDumpedMessage(o map[string]any) bool {
	blocks, _ := o["blocks"].([]any)
	llamaIndex := o["role"] != nil && o["additional_kwargs"] != nil &&
		everyObject(blocks, func(b map[string]any) bool { return b["block_type"] != nil })
	return llamaIndex || (typeRole(o) != "" && o["content"] != nil)
}

// typeRole is the role of a message that names it with `type`, as LangChain dumps one; empty for any other object.
func typeRole(o map[string]any) string {
	if o["additional_kwargs"] == nil || o["response_metadata"] == nil {
		return ""
	}
	switch kind, _ := o["type"].(string); kind {
	case "human", "ai", "system", "tool":
		return kind
	case "AIMessageChunk":
		return "ai"
	}
	return ""
}

// everyObject is whether the list has items and each is an object that matches.
func everyObject(list []any, matches func(map[string]any) bool) bool {
	return len(list) > 0 && !slices.ContainsFunc(list, func(item any) bool {
		o, ok := item.(map[string]any)
		return !ok || !matches(o)
	})
}

func isObject(v any) bool {
	_, ok := v.(map[string]any)
	return ok
}

func isList(v any) bool {
	_, ok := v.([]any)
	return ok
}
