// Package llm provides a unified interface for LLM API calls.
// Currently only Anthropic Messages API is implemented.
package llm

import "context"

// ---------------------------------------------------------------------------
// Client interface
// ---------------------------------------------------------------------------

// Client abstracts an LLM API provider.
type Client interface {
	// Chat sends a request to the LLM and returns the response.
	Chat(ctx context.Context, req *ChatRequest) (*ChatResponse, error)
}

// ---------------------------------------------------------------------------
// Request types
// ---------------------------------------------------------------------------

// ChatRequest is a unified chat completion request.
type ChatRequest struct {
	Model       string
	System      string       // system prompt
	Messages    []Message    // conversation history
	Tools       []ToolDef    // available tools
	MaxTokens   int          // max output tokens
	Temperature float64      // 0.0 to 1.0
}

// Message represents one turn in the conversation.
type Message struct {
	Role        Role         // "user", "assistant", "tool"
	Content     string       // text content (for user/assistant text)
	ToolCalls   []ToolCall   // for assistant tool_use
	ToolCallID  string       // for tool_result messages (single result)
	Name        string       // tool name (for tool_result messages, single result)
	ToolResults []ToolResult // for multiple tool results in ONE message (Anthropic requires this)
}

// ToolResult is a single tool execution result within a bundled message.
type ToolResult struct {
	ToolCallID string
	Name       string
	Content    string
}

// Role indicates who sent the message.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// ToolCall represents a tool invocation requested by the LLM.
type ToolCall struct {
	ID        string         // tool_use id
	Name      string         // function name
	Arguments map[string]any // function arguments
}

// ToolDef describes an available tool for the LLM.
type ToolDef struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Parameters  Parameters  `json:"input_schema"`
}

// Parameters is the JSON Schema for a tool's arguments.
type Parameters struct {
	Type       string             `json:"type"`
	Properties map[string]Property `json:"properties,omitempty"`
	Required   []string            `json:"required,omitempty"`
}

// Property describes one parameter.
type Property struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Enum        []string `json:"enum,omitempty"`
}

// ---------------------------------------------------------------------------
// Response types
// ---------------------------------------------------------------------------

// ChatResponse is the unified chat completion response.
type ChatResponse struct {
	Content    string     // text content (empty if tool calls)
	Reasoning  string     // thinking / reasoning content (Claude thinking blocks, OpenAI o1/r1 reasoning)
	ToolCalls  []ToolCall // tool calls (empty if text response)
	StopReason string     // "end_turn", "tool_use", "max_tokens", "stop"
	Usage      Usage
	ID         string // provider-specific message ID
}

// Usage tracks token consumption.
type Usage struct {
	InputTokens  int
	OutputTokens int
}
