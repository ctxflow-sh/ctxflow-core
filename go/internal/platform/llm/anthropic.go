package llm

import (
	"context"
	"encoding/json"
	"net/http"
)

// The Messages API of Anthropic, with its JSON output format.

type outputFormat struct {
	Type   string          `json:"type"`
	Schema json.RawMessage `json:"schema"`
}

type outputConfig struct {
	Format outputFormat `json:"format"`
}

type messagesRequest struct {
	Model        string        `json:"model"`
	MaxTokens    int           `json:"max_tokens"`
	Messages     []chatMessage `json:"messages"`
	OutputConfig *outputConfig `json:"output_config,omitempty"`
}

type messagesResponse struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StopReason string `json:"stop_reason"`
	Usage      struct {
		InputTokens         int `json:"input_tokens"`
		CacheCreationTokens int `json:"cache_creation_input_tokens"`
		CacheReadTokens     int `json:"cache_read_input_tokens"`
		OutputTokens        int `json:"output_tokens"`
	} `json:"usage"`
}

// anthropicBody is the request body of a question.
func anthropicBody(provider Provider, req Request) messagesRequest {
	prompt := req.Prompt
	if provider == AnthropicCompatible {
		prompt = withSchema(req)
	}
	return messagesRequest{
		Model:        req.Model,
		MaxTokens:    req.MaxOutputTokens,
		Messages:     []chatMessage{{Role: "user", Content: prompt}},
		OutputConfig: &outputConfig{Format: outputFormat{Type: "json_schema", Schema: req.Schema}},
	}
}

// askAnthropic returns the text of the answer: the last text block, after any thinking.
func (c *Client) askAnthropic(ctx context.Context, req Request) (string, Usage, error) {
	body := anthropicBody(c.provider, req)
	answer, spent, err := ask[messagesResponse](ctx, c, "/messages", &body, c.provider == AnthropicCompatible,
		func() { body.OutputConfig = nil })
	if err != nil {
		return "", Usage{}, err
	}
	u := answer.Usage
	usage := spent.plus(Usage{InputTokens: u.InputTokens + u.CacheCreationTokens + u.CacheReadTokens, OutputTokens: u.OutputTokens})
	if answer.StopReason == "refusal" {
		return "", usage, &Error{Kind: ErrRefusal, Status: http.StatusOK, Usage: usage}
	}
	// A cut answer and an output that never matched the schema have other stop reasons.
	if answer.StopReason != "end_turn" {
		return "", usage, &Error{Kind: ErrInvalidAnswer, Status: http.StatusOK, Usage: usage}
	}
	text := ""
	for _, block := range answer.Content {
		if block.Type == "text" {
			text = block.Text
		}
	}
	return text, usage, nil
}
