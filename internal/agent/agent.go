package agent

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/terminus-io/hermitcrab/internal/llm"
	"github.com/terminus-io/hermitcrab/internal/tool"
)

// ---------------------------------------------------------------------------
// Agent — the core orchestrator
// ---------------------------------------------------------------------------

// Agent orchestrates the LLM + tool execution loop.
type Agent struct {
	llmClient   llm.Client
	toolReg     *tool.Registry
	prompt      *PromptBuilder
	model       string
	maxTokens   int
	maxIters    int
	temperature float64
}

// New creates a new Agent.
func New(client llm.Client, reg *tool.Registry, prompt *PromptBuilder, model string, maxTokens, maxIters int) *Agent {
	return &Agent{
		llmClient:   client,
		toolReg:     reg,
		prompt:      prompt,
		model:       model,
		maxTokens:   maxTokens,
		maxIters:    maxIters,
		temperature: 0.0, // deterministic by default
	}
}

// ---------------------------------------------------------------------------
// RunTurn — main entry point
// ---------------------------------------------------------------------------

// RunTurn processes a user message and returns the agent's text response.
// It handles the full agent loop: build system prompt → call LLM → execute tools → repeat.
//
// Returns: (content, reasoning, messages, error).
// Reasoning is accumulated from all LLM iterations (Claude thinking blocks, o1/r1 reasoning).
func (a *Agent) RunTurn(ctx context.Context, history []llm.Message, userMessage string) (string, string, []llm.Message, error) {
	// Build the full message list.
	messages := a.prepareMessages(history, userMessage)

	slog.Debug("agent: starting turn", "history_msgs", len(history), "total_msgs", len(messages))

	var finalContent string
	var allReasoning string

	for iter := 0; iter < a.maxIters; iter++ {
		slog.Debug("agent: iteration", "iter", iter, "msg_count", len(messages))

		// Build system prompt (cached snapshot).
		systemPrompt := a.prompt.Build()

		req := &llm.ChatRequest{
			Model:       a.model,
			System:      systemPrompt,
			Messages:    messages,
			Tools:       convertToolDefs(a.toolReg.ToolDefs()),
			MaxTokens:   a.maxTokens,
			Temperature: a.temperature,
		}

		resp, err := a.llmClient.Chat(ctx, req)
		if err != nil {
			return "", "", messages, fmt.Errorf("agent: llm call: %w", err)
		}

		// Accumulate reasoning from this iteration.
		if resp.Reasoning != "" {
			if allReasoning != "" {
				allReasoning += "\n"
			}
			allReasoning += resp.Reasoning
		}

		slog.Debug("agent: llm response",
			"stop_reason", resp.StopReason,
			"content_len", len(resp.Content),
			"tool_calls", len(resp.ToolCalls),
			"input_tokens", resp.Usage.InputTokens,
			"output_tokens", resp.Usage.OutputTokens,
		)

		// If the response has text but no tool calls, we're done.
		if len(resp.ToolCalls) == 0 {
			finalContent = strings.TrimSpace(resp.Content)
			if finalContent == "" {
				finalContent, err = a.synthesizeFinalResponse(ctx, messages, userMessage)
				if err != nil {
					return "", allReasoning, messages, err
				}
			}
			// Add assistant message to history.
			messages = append(messages, llm.Message{
				Role:    llm.RoleAssistant,
				Content: finalContent,
			})
			break
		}

		// Build assistant message with tool calls.
		assistantMsg := llm.Message{
			Role:      llm.RoleAssistant,
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
		}
		messages = append(messages, assistantMsg)

		// Execute all tool calls and bundle results into a single message.
		// Anthropic requires all tool_result blocks in one user message.
		toolResults := make([]llm.ToolResult, 0, len(resp.ToolCalls))
		for _, tc := range resp.ToolCalls {
			toolResult := a.executeTool(ctx, tc)
			toolResults = append(toolResults, llm.ToolResult{
				ToolCallID: tc.ID,
				Name:       tc.Name,
				Content:    toolResult,
			})
		}
		messages = append(messages, llm.Message{
			Role:        llm.RoleTool,
			ToolResults: toolResults,
		})

		// If we've hit the max iterations, return whatever we have.
		if iter == a.maxIters-1 {
			finalContent, err = a.synthesizeFinalResponse(ctx, messages, userMessage)
			if err != nil {
				return "", allReasoning, messages, err
			}
			messages = append(messages, llm.Message{
				Role:    llm.RoleAssistant,
				Content: finalContent,
			})
			slog.Warn("agent: max iterations reached", "max_iters", a.maxIters)
		}
	}

	if strings.TrimSpace(finalContent) == "" {
		return "", allReasoning, messages, fmt.Errorf("agent: empty final response")
	}
	return finalContent, allReasoning, messages, nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func (a *Agent) prepareMessages(history []llm.Message, userMessage string) []llm.Message {
	messages := make([]llm.Message, 0, len(history)+1)

	// Copy history.
	messages = append(messages, history...)

	// Add the user message.
	messages = append(messages, llm.Message{
		Role:    llm.RoleUser,
		Content: userMessage,
	})

	return messages
}

func (a *Agent) executeTool(ctx context.Context, tc llm.ToolCall) string {
	t := a.toolReg.Get(tc.Name)
	if t == nil {
		return fmt.Sprintf("Error: tool %q not found. Available tools: %s",
			tc.Name, strings.Join(a.toolReg.Names(), ", "))
	}

	slog.Debug("agent: executing tool", "tool", tc.Name)
	result, err := t.Execute(ctx, tc.Arguments)
	if err != nil {
		slog.Warn("agent: tool execution error", "tool", tc.Name, "err", err)
		return fmt.Sprintf("Error executing %s: %v", tc.Name, err)
	}

	return result
}

func (a *Agent) synthesizeFinalResponse(ctx context.Context, messages []llm.Message, userMessage string) (string, error) {
	synthesisMessages := append([]llm.Message{}, messages...)
	synthesisMessages = append(synthesisMessages, llm.Message{
		Role: llm.RoleUser,
		Content: "Produce the final answer to the original user request using only the conversation and tool results above. " +
			"Do not call tools. Do not say you are still checking. If the task could not be completed, explain the blocker clearly.\n\n" +
			"Original user request:\n" + userMessage,
	})

	resp, err := a.llmClient.Chat(ctx, &llm.ChatRequest{
		Model:       a.model,
		System:      a.prompt.Build(),
		Messages:    synthesisMessages,
		MaxTokens:   a.maxTokens,
		Temperature: a.temperature,
	})
	if err != nil {
		return "", fmt.Errorf("agent: synthesize final response: %w", err)
	}
	content := strings.TrimSpace(resp.Content)
	if content == "" {
		return "", fmt.Errorf("agent: synthesize final response: empty response")
	}
	return content, nil
}

// SystemPrompt returns the current system prompt (useful for debugging).
func (a *Agent) SystemPrompt() string {
	return a.prompt.Build()
}

// convertToolDefs converts tool.ToolDef to llm.ToolDef.
func convertToolDefs(tds []tool.ToolDef) []llm.ToolDef {
	result := make([]llm.ToolDef, len(tds))
	for i, td := range tds {
		result[i] = llm.ToolDef{
			Name:        td.Name,
			Description: td.Description,
			Parameters: llm.Parameters{
				Type:       td.Parameters.Type,
				Properties: convertProperties(td.Parameters.Properties),
				Required:   td.Parameters.Required,
			},
		}
	}
	return result
}

func convertProperties(props map[string]tool.Property) map[string]llm.Property {
	if props == nil {
		return nil
	}
	result := make(map[string]llm.Property, len(props))
	for k, v := range props {
		result[k] = llm.Property{
			Type:        v.Type,
			Description: v.Description,
			Enum:        v.Enum,
		}
	}
	return result
}
