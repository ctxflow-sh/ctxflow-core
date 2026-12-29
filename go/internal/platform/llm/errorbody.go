package llm

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
)

// errorBody is the body of a failed response, in the shapes of the providers and of the compatible servers: "error" as
// an object or a string, "message", or the "detail" of a request validation.
type errorBody struct {
	Error   json.RawMessage `json:"error"`
	Message json.RawMessage `json:"message"`
	Detail  json.RawMessage `json:"detail"`
	Usage   struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		// The names of the Messages API.
		InputTokens         int `json:"input_tokens"`
		CacheCreationTokens int `json:"cache_creation_input_tokens"`
		CacheReadTokens     int `json:"cache_read_input_tokens"`
		OutputTokens        int `json:"output_tokens"`
	} `json:"usage"`
}

// parseErrorBody reads the body of a failed response: one object, or an array that holds one. Anything else is empty.
func parseErrorBody(body []byte) errorBody {
	var doc errorBody
	if json.Unmarshal(body, &doc) == nil {
		return doc
	}
	var list []errorBody
	if json.Unmarshal(body, &list) == nil && len(list) == 1 {
		return list[0]
	}
	return errorBody{}
}

type errorObject struct {
	Code    any    `json:"code"`
	Message string `json:"message"`
	Param   string `json:"param"`
}

func (b errorBody) object() errorObject {
	var o errorObject
	if json.Unmarshal(b.Error, &o) != nil {
		return errorObject{}
	}
	return o
}

func (b errorBody) code() any { return b.object().Code }

func (b errorBody) usage() Usage {
	u := b.Usage
	return Usage{
		InputTokens:  cmp.Or(u.PromptTokens, u.InputTokens+u.CacheCreationTokens+u.CacheReadTokens),
		OutputTokens: cmp.Or(u.CompletionTokens, u.OutputTokens),
	}
}

// formatWords are how an error names the structured response format.
var formatWords = []string{"response_format", "response format", "json_schema", "json schema", "structured output", "output_config", "output_format", "grammar"}

// unnamedExtra is how a validation refuses a field without saying which one.
const unnamedExtra = "extra inputs are not permitted"

type validationDetail struct {
	Location []any  `json:"loc"`
	Message  string `json:"msg"`
}

func (b errorBody) details() []validationDetail {
	var details []validationDetail
	if json.Unmarshal(b.Detail, &details) != nil {
		return nil
	}
	return details
}

// refusesUnnamed reports whether the error refuses a field of the request and names none. The response format is the
// one field of a question that a server may not know.
func (b errorBody) refusesUnnamed() bool {
	unnamed := func(t string) bool {
		return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(t)), ".") == unnamedExtra
	}
	object := b.object()
	if object.Param == "" && slices.ContainsFunc([]string{object.Message, text(b.Error), text(b.Message), text(b.Detail)}, unnamed) {
		return true
	}
	return slices.ContainsFunc(b.details(), func(d validationDetail) bool {
		return unnamed(d.Message) && !slices.ContainsFunc(d.Location, func(part any) bool { return part != "body" })
	})
}

// aboutFormat reports whether the error is about the response format. It reads the messages and the place of the error,
// never the echo of the request that a validation detail may hold.
func (b errorBody) aboutFormat() bool {
	object := b.object()
	texts := []string{object.Message, object.Param, text(b.Error), text(b.Message), text(b.Detail)}
	for _, d := range b.details() {
		texts = append(texts, d.Message)
		for _, part := range d.Location {
			if name, ok := part.(string); ok {
				texts = append(texts, name)
			}
		}
	}
	return slices.ContainsFunc(texts, func(t string) bool {
		t = strings.ToLower(t)
		return slices.ContainsFunc(formatWords, func(word string) bool { return strings.Contains(t, word) })
	})
}

// text is the value of raw when it is a string.
func text(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}
