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

// OpenAIClient implements Client for the OpenAI Chat Completions API
// and compatible providers (DeepSeek, Qwen, etc.).
type OpenAIClient struct {
	baseURL string
	apiKey  string
	client  *http.Client
}

// NewOpenAI creates a new OpenAI-compatible client.
func NewOpenAI(baseURL, apiKey string) *OpenAIClient {
	if baseURL == "" {
		baseURL = "https://api.openai.com"
	}
	baseURL = strings.TrimRight(baseURL, "/")

	return &OpenAIClient{
		baseURL: baseURL,
		apiKey:  apiKey,
		client:  &http.Client{},
	}
}

func (c *OpenAIClient) Chat(ctx context.Context, req *ChatRequest) (*ChatResponse, error) {
	body, err := c.buildRequest(req)
	if err != nil {
		return nil, fmt.Errorf("openai: build request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("openai: create request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("openai: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("openai: read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openai: %s (status %d): %s", resp.Status, resp.StatusCode, string(respBody))
	}

	return c.parseResponse(respBody)
}

// ---------------------------------------------------------------------------
// Request building
// ---------------------------------------------------------------------------

type openaiReq struct {
	Model       string          `json:"model"`
	Messages    []openaiMsg     `json:"messages"`
	Tools       []openaiTool    `json:"tools,omitempty"`
	MaxTokens   int             `json:"max_tokens,omitempty"`
	Temperature float64         `json:"temperature,omitempty"`
}

type openaiTool struct {
	Type     string            `json:"type"`
	Function openaiFunction   `json:"function"`
}

type openaiFunction struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Parameters  Parameters `json:"parameters"`
}

type openaiMsg struct {
	Role             string           `json:"role"`
	Content          any              `json:"content,omitempty"`
	ReasoningContent string           `json:"reasoning_content,omitempty"` // o1, o3, deepseek-r1
	ToolCalls        []openaiToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string           `json:"tool_call_id,omitempty"`
	Name             string           `json:"name,omitempty"`
}

type openaiToolCall struct {
	ID       string            `json:"id"`
	Type     string            `json:"type"`
	Function openaiFuncCall    `json:"function"`
}

type openaiFuncCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

func (c *OpenAIClient) buildRequest(req *ChatRequest) ([]byte, error) {
	or := openaiReq{
		Model:       req.Model,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
	}

	// System prompt as a message.
	if req.System != "" {
		or.Messages = append(or.Messages, openaiMsg{
			Role:    "system",
			Content: req.System,
		})
	}

	// Conversation messages.
	for _, msg := range req.Messages {
		om := openaiMsg{Role: string(msg.Role)}
		switch msg.Role {
		case RoleUser:
			om.Content = msg.Content
		case RoleAssistant:
			om.Content = msg.Content
			if len(msg.ToolCalls) > 0 {
				om.Content = ""
				for _, tc := range msg.ToolCalls {
					argsJSON, _ := json.Marshal(tc.Arguments)
					om.ToolCalls = append(om.ToolCalls, openaiToolCall{
						ID:   tc.ID,
						Type: "function",
						Function: openaiFuncCall{
							Name:      tc.Name,
							Arguments: string(argsJSON),
						},
					})
				}
			}
		case RoleTool:
			// If bundled results, split into individual messages (OpenAI uses one per).
			if len(msg.ToolResults) > 0 {
				for _, tr := range msg.ToolResults {
					trMsg := openaiMsg{
						Role:       "tool",
						Content:    tr.Content,
						ToolCallID: tr.ToolCallID,
						Name:       tr.Name,
					}
					or.Messages = append(or.Messages, trMsg)
				}
				continue // don't append the original msg
			}
			om.Content = msg.Content
			om.ToolCallID = msg.ToolCallID
			om.Name = msg.Name
		}
		or.Messages = append(or.Messages, om)
	}

	// Tools.
	if len(req.Tools) > 0 {
		or.Tools = make([]openaiTool, 0, len(req.Tools))
		for _, t := range req.Tools {
			or.Tools = append(or.Tools, openaiTool{
				Type: "function",
				Function: openaiFunction{
					Name:        t.Name,
					Description: t.Description,
					Parameters:  t.Parameters,
				},
			})
		}
	}

	return json.Marshal(or)
}

// ---------------------------------------------------------------------------
// Response parsing
// ---------------------------------------------------------------------------

type openaiResp struct {
	ID      string         `json:"id"`
	Choices []openaiChoice `json:"choices"`
	Usage   openaiUsage    `json:"usage"`
}

type openaiChoice struct {
	Index        int        `json:"index"`
	Message      openaiMsg  `json:"message"`
	FinishReason string     `json:"finish_reason"`
}

type openaiUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

func (c *OpenAIClient) parseResponse(body []byte) (*ChatResponse, error) {
	var or openaiResp
	if err := json.Unmarshal(body, &or); err != nil {
		return nil, fmt.Errorf("openai: parse response: %w", err)
	}

	if len(or.Choices) == 0 {
		return nil, fmt.Errorf("openai: no choices in response")
	}

	choice := or.Choices[0]
	resp := &ChatResponse{
		ID:         or.ID,
		StopReason: mapFinishReason(choice.FinishReason),
		Usage: Usage{
			InputTokens:  or.Usage.PromptTokens,
			OutputTokens: or.Usage.CompletionTokens,
		},
	}

	// Text content.
	if choice.Message.Content != nil {
		switch v := choice.Message.Content.(type) {
		case string:
			resp.Content = v
		}
	}

	// Reasoning content (o1, o3, deepseek-r1, etc.).
	if choice.Message.ReasoningContent != "" {
		resp.Reasoning = choice.Message.ReasoningContent
	}

	// Tool calls.
	for _, tc := range choice.Message.ToolCalls {
		var args map[string]any
		if err := json.Unmarshal([]byte(tc.Function.Arguments), &args); err != nil {
			args = map[string]any{"_raw": tc.Function.Arguments}
		}
		resp.ToolCalls = append(resp.ToolCalls, ToolCall{
			ID:        tc.ID,
			Name:      tc.Function.Name,
			Arguments: args,
		})
	}

	return resp, nil
}

func mapFinishReason(reason string) string {
	switch reason {
	case "stop":
		return "end_turn"
	case "tool_calls":
		return "tool_use"
	case "length":
		return "max_tokens"
	default:
		return reason
	}
}
