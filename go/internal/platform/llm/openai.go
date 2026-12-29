package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// The Chat Completions API: the one that OpenAI and the compatible servers both speak.

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type jsonSchemaFormat struct {
	Name   string          `json:"name"`
	Strict bool            `json:"strict"`
	Schema json.RawMessage `json:"schema"`
}

type responseFormat struct {
	Type       string           `json:"type"`
	JSONSchema jsonSchemaFormat `json:"json_schema"`
}

type chatRequest struct {
	Model          string          `json:"model"`
	Messages       []chatMessage   `json:"messages"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
	// OpenAI names the output limit max_completion_tokens; compatible servers, old ones included, take max_tokens.
	MaxCompletionTokens int `json:"max_completion_tokens,omitempty"`
	MaxTokens           int `json:"max_tokens,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
			Refusal string `json:"refusal"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// withSchema is the prompt of a compatible server: such a server may ignore the response format or refuse it, so the
// prompt also asks for the schema.
func withSchema(req Request) string {
	return fmt.Sprintf("%s\n\nAnswer with one JSON object that matches this JSON Schema, and nothing else:\n%s", req.Prompt, req.Schema)
}

// openAIBody is the request body of a question.
func openAIBody(provider Provider, req Request) chatRequest {
	prompt := req.Prompt
	if provider == OpenAICompatible {
		prompt = withSchema(req)
	}
	body := chatRequest{
		Model:    req.Model,
		Messages: []chatMessage{{Role: "user", Content: prompt}},
		ResponseFormat: &responseFormat{
			Type: "json_schema", JSONSchema: jsonSchemaFormat{Name: "answer", Strict: true, Schema: req.Schema},
		},
	}
	if provider == OpenAICompatible {
		body.MaxTokens = req.MaxOutputTokens
	} else {
		body.MaxCompletionTokens = req.MaxOutputTokens
	}
	return body
}

// RequestSize is the bytes of the request Complete sends first to an openai_compatible server, the largest of the
// request bodies of the providers.
func RequestSize(req Request) (int, error) {
	raw, err := json.Marshal(openAIBody(OpenAICompatible, req))
	if err != nil {
		return 0, &Error{Kind: ErrRejected}
	}
	return len(raw), nil
}

// askOpenAI returns the text of the answer. A refused response format is left out on a second request.
func (c *Client) askOpenAI(ctx context.Context, req Request) (string, Usage, error) {
	body := openAIBody(c.provider, req)
	answer, spent, err := ask[chatResponse](ctx, c, "/chat/completions", &body, c.provider == OpenAICompatible,
		func() { body.ResponseFormat = nil })
	if err != nil {
		return "", Usage{}, err
	}
	usage := spent.plus(Usage{InputTokens: answer.Usage.PromptTokens, OutputTokens: answer.Usage.CompletionTokens})
	if len(answer.Choices) > 0 && (answer.Choices[0].Message.Refusal != "" || answer.Choices[0].FinishReason == "content_filter") {
		return "", usage, &Error{Kind: ErrRefusal, Status: http.StatusOK, Usage: usage}
	}
	if len(answer.Choices) == 0 || answer.Choices[0].FinishReason != "stop" {
		return "", usage, &Error{Kind: ErrInvalidAnswer, Status: http.StatusOK, Usage: usage}
	}
	return answer.Choices[0].Message.Content, usage, nil
}

// ask posts a question to path. When the server may refuse the response format and does, the format is dropped from
// body, a pointer, and the question is sent once more. It returns what the refused request had cost, which an error of
// the second one already counts.
func ask[A any](ctx context.Context, c *Client, path string, body any, mayRefuse bool, dropFormat func()) (A, Usage, error) {
	answer, err := post[A](ctx, c, path, body)
	refused, ok := errors.AsType[*Error](err)
	if !mayRefuse || !ok || !refused.aboutFormat {
		return answer, Usage{}, err
	}
	dropFormat()
	answer, err = post[A](ctx, c, path, body)
	if failed, ok := errors.AsType[*Error](err); ok {
		failed.Usage = refused.Usage.plus(failed.Usage)
	}
	return answer, refused.Usage, err
}

func post[A any](ctx context.Context, c *Client, path string, body any) (A, error) {
	var answer A
	raw, err := json.Marshal(body)
	if err != nil {
		return answer, &Error{Kind: ErrRejected}
	}
	err = c.send(ctx, http.MethodPost, path, raw, &answer)
	return answer, err
}

func (u Usage) plus(other Usage) Usage {
	return Usage{InputTokens: u.InputTokens + other.InputTokens, OutputTokens: u.OutputTokens + other.OutputTokens}
}
