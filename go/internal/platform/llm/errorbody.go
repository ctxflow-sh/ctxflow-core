package llm

import (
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
	return Usage{InputTokens: b.Usage.PromptTokens, OutputTokens: b.Usage.CompletionTokens}
}

// formatWords are how an error names the structured response format.
var formatWords = []string{"response_format", "response format", "json_schema", "json schema", "structured output", "output_config", "grammar"}

// aboutFormat reports whether the error is about the response format. It reads the messages and the place of the error,
// never the echo of the request that a validation detail may hold.
func (b errorBody) aboutFormat() bool {
	object := b.object()
	texts := []string{object.Message, object.Param, text(b.Error), text(b.Message), text(b.Detail)}
	var details []struct {
		Location []any  `json:"loc"`
		Message  string `json:"msg"`
	}
	if json.Unmarshal(b.Detail, &details) == nil {
		for _, d := range details {
			texts = append(texts, d.Message)
			for _, part := range d.Location {
				if name, ok := part.(string); ok {
					texts = append(texts, name)
				}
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
