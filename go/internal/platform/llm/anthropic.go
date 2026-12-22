package llm

import (
	"context"
	"encoding/json"
	"net/http"
)

// The Messages API of Anthropic, with its JSON output format.

// anthropicMaxTokens is the ceiling of an answer, thinking included; the API requires one.
const anthropicMaxTokens = 16000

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
	OutputConfig outputConfig  `json:"output_config"`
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

// askAnthropic returns the text of the answer: the last text block, after any thinking.
func (c *Client) askAnthropic(ctx context.Context, req Request) (string, Usage, error) {
	raw, err := json.Marshal(messagesRequest{
		Model:        req.Model,
		MaxTokens:    anthropicMaxTokens,
		Messages:     []chatMessage{{Role: "user", Content: req.Prompt}},
		OutputConfig: outputConfig{Format: outputFormat{Type: "json_schema", Schema: req.Schema}},
	})
	if err != nil {
		return "", Usage{}, &Error{Kind: ErrRejected}
	}
	var answer messagesResponse
	if err := c.send(ctx, http.MethodPost, "/messages", raw, &answer); err != nil {
		return "", Usage{}, err
	}
	u := answer.Usage
	usage := Usage{InputTokens: u.InputTokens + u.CacheCreationTokens + u.CacheReadTokens, OutputTokens: u.OutputTokens}
	// A refusal, a cut answer and an output that never matched the schema have other stop reasons.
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
