package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ---------------------------------------------------------------------------
// Anthropic Messages API client
// ---------------------------------------------------------------------------

// AnthropicClient implements Client for the Anthropic Messages API.
type AnthropicClient struct {
	baseURL    string
	apiKey     string
	apiVersion string
	client     *http.Client
}

// NewAnthropic creates a new Anthropic API client.
func NewAnthropic(baseURL, apiKey string) *AnthropicClient {
	if baseURL == "" {
		baseURL = "https://api.anthropic.com"
	}
	baseURL = strings.TrimRight(baseURL, "/")

	return &AnthropicClient{
		baseURL:    baseURL,
		apiKey:     apiKey,
		apiVersion: "2023-06-01",
		client:     &http.Client{},
	}
}

// Chat sends a synchronous chat completion request to Anthropic.
func (c *AnthropicClient) Chat(ctx context.Context, req *ChatRequest) (*ChatResponse, error) {
	body, err := c.buildRequest(req)
	if err != nil {
		return nil, fmt.Errorf("anthropic: build request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("anthropic: create request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", c.apiKey)
	httpReq.Header.Set("anthropic-version", c.apiVersion)

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("anthropic: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("anthropic: read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("anthropic: %s (status %d): %s", resp.Status, resp.StatusCode, string(respBody))
	}

	return c.parseResponse(respBody)
}

// ---------------------------------------------------------------------------
// Request building
// ---------------------------------------------------------------------------

type anthropicReq struct {
	Model       string            `json:"model"`
	MaxTokens   int               `json:"max_tokens"`
	System      any               `json:"system,omitempty"`
	Messages    []anthropicMsg    `json:"messages"`
	Tools       []anthropicTool   `json:"tools,omitempty"`
	Temperature float64           `json:"temperature,omitempty"`
	Thinking    any               `json:"thinking,omitempty"`
}

type anthropicTool struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	InputSchema Parameters `json:"input_schema"`
}

type anthropicMsg struct {
	Role    string         `json:"role"`
	Content any            `json:"content"`
}

type anthropicTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type anthropicToolUseContent struct {
	Type  string         `json:"type"`
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Input map[string]any `json:"input"`
}

type anthropicToolResultContent struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
}

func (c *AnthropicClient) buildRequest(req *ChatRequest) ([]byte, error) {
	ar := anthropicReq{
		Model:       req.Model,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
		// Enable extended thinking for Claude models that support it.
		Thinking: map[string]any{
			"type":          "enabled",
			"budget_tokens": min(req.MaxTokens/4, 4000),
		},
	}

	// System prompt.
	if req.System != "" {
		ar.System = []anthropicTextContent{{Type: "text", Text: req.System}}
	}

	// Messages.
	ar.Messages = make([]anthropicMsg, 0, len(req.Messages))
	for _, msg := range req.Messages {
		role := string(msg.Role)
		// Anthropic uses "user" role for tool_result messages, not "tool".
		if msg.Role == RoleTool {
			role = "user"
		}
		am := anthropicMsg{Role: role}
		am.Content = c.buildContent(msg)
		ar.Messages = append(ar.Messages, am)
	}

	// Tools.
	if len(req.Tools) > 0 {
		ar.Tools = make([]anthropicTool, 0, len(req.Tools))
		for _, t := range req.Tools {
			ar.Tools = append(ar.Tools, anthropicTool{
				Name:        t.Name,
				Description: t.Description,
				InputSchema: t.Parameters,
			})
		}
	}

	return json.Marshal(ar)
}

func (c *AnthropicClient) buildContent(msg Message) any {
	if msg.Role == RoleTool {
		// Anthropic requires all tool_results in a single user message.
		if len(msg.ToolResults) > 0 {
			blocks := make([]anthropicToolResultContent, 0, len(msg.ToolResults))
			for _, tr := range msg.ToolResults {
				blocks = append(blocks, anthropicToolResultContent{
					Type:      "tool_result",
					ToolUseID: tr.ToolCallID,
					Content:   tr.Content,
				})
			}
			return blocks
		}
		// Legacy: single tool result.
		return []anthropicToolResultContent{{
			Type:      "tool_result",
			ToolUseID: msg.ToolCallID,
			Content:   msg.Content,
		}}
	}

	if msg.Role == RoleAssistant && len(msg.ToolCalls) > 0 {
		// Assistant with tool calls — array of text + tool_use blocks.
		blocks := make([]any, 0, len(msg.ToolCalls)+1)
		if msg.Content != "" {
			blocks = append(blocks, anthropicTextContent{Type: "text", Text: msg.Content})
		}
		for _, tc := range msg.ToolCalls {
			blocks = append(blocks, anthropicToolUseContent{
				Type:  "tool_use",
				ID:    tc.ID,
				Name:  tc.Name,
				Input: tc.Arguments,
			})
		}
		return blocks
	}

	// Simple text message (user or assistant without tool calls).
	return []anthropicTextContent{{Type: "text", Text: msg.Content}}
}

// ---------------------------------------------------------------------------
// Response parsing
// ---------------------------------------------------------------------------

type anthropicResp struct {
	ID      string               `json:"id"`
	Type    string               `json:"type"`
	Role    string               `json:"role"`
	Content []anthropicRespBlock `json:"content"`
	StopReason string            `json:"stop_reason"`
	Usage      anthropicUsage    `json:"usage"`
}

type anthropicRespBlock struct {
	Type     string         `json:"type"`
	Text     string         `json:"text,omitempty"`
	Thinking string         `json:"thinking,omitempty"` // Claude extended thinking
	ID       string         `json:"id,omitempty"`
	Name     string         `json:"name,omitempty"`
	Input    map[string]any `json:"input,omitempty"`
}

type anthropicUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

func (c *AnthropicClient) parseResponse(body []byte) (*ChatResponse, error) {
	var ar anthropicResp
	if err := json.Unmarshal(body, &ar); err != nil {
		return nil, fmt.Errorf("anthropic: parse response: %w", err)
	}

	resp := &ChatResponse{
		ID:         ar.ID,
		StopReason: ar.StopReason,
		Usage: Usage{
			InputTokens:  ar.Usage.InputTokens,
			OutputTokens: ar.Usage.OutputTokens,
		},
	}

	for _, block := range ar.Content {
		switch block.Type {
		case "text":
			if resp.Content != "" {
				resp.Content += "\n"
			}
			resp.Content += block.Text
		case "thinking":
			if resp.Reasoning != "" {
				resp.Reasoning += "\n"
			}
			resp.Reasoning += block.Thinking
		case "tool_use":
			resp.ToolCalls = append(resp.ToolCalls, ToolCall{
				ID:        block.ID,
				Name:      block.Name,
				Arguments: block.Input,
			})
		}
	}

	return resp, nil
}
