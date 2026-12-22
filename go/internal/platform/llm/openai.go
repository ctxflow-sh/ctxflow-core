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

// askOpenAI returns the text of the answer. A compatible server may ignore the response format or refuse it, so its
// prompt also asks for the schema, and a refused format is left out on a second request.
func (c *Client) askOpenAI(ctx context.Context, req Request) (string, Usage, error) {
	prompt := req.Prompt
	if c.provider == OpenAICompatible {
		prompt = fmt.Sprintf("%s\n\nAnswer with one JSON object that matches this JSON Schema, and nothing else:\n%s", prompt, req.Schema)
	}
	body := chatRequest{
		Model:    req.Model,
		Messages: []chatMessage{{Role: "user", Content: prompt}},
		ResponseFormat: &responseFormat{
			Type: "json_schema", JSONSchema: jsonSchemaFormat{Name: "answer", Strict: true, Schema: req.Schema},
		},
	}
	answer, err := c.chat(ctx, body)
	if c.provider == OpenAICompatible && formatRefused(err) {
		body.ResponseFormat = nil
		answer, err = c.chat(ctx, body)
	}
	if err != nil {
		return "", Usage{}, err
	}
	usage := Usage{InputTokens: answer.Usage.PromptTokens, OutputTokens: answer.Usage.CompletionTokens}
	if len(answer.Choices) == 0 || answer.Choices[0].Message.Refusal != "" || answer.Choices[0].FinishReason != "stop" {
		return "", usage, &Error{Kind: ErrInvalidAnswer, Status: http.StatusOK, Usage: usage}
	}
	return answer.Choices[0].Message.Content, usage, nil
}

func (c *Client) chat(ctx context.Context, body chatRequest) (chatResponse, error) {
	var answer chatResponse
	raw, err := json.Marshal(body)
	if err != nil {
		return answer, &Error{Kind: ErrRejected}
	}
	err = c.send(ctx, http.MethodPost, "/chat/completions", raw, &answer)
	return answer, err
}

func formatRefused(err error) bool {
	var failed *Error
	return errors.As(err, &failed) && failed.Kind == ErrRejected &&
		(failed.Status == http.StatusBadRequest || failed.Status == http.StatusUnprocessableEntity)
}
