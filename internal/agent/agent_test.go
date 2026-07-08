package agent_test

import (
	"context"
	"strings"
	"testing"

	"github.com/terminus-io/hermitcrab/internal/agent"
	"github.com/terminus-io/hermitcrab/internal/llm"
	"github.com/terminus-io/hermitcrab/internal/memory"
	"github.com/terminus-io/hermitcrab/internal/skill"
	"github.com/terminus-io/hermitcrab/internal/tool"
)

// mockLLM implements llm.Client for testing.
type mockLLM struct {
	responses []*llm.ChatResponse
	requests  []*llm.ChatRequest
	callCount int
}

func (m *mockLLM) Chat(ctx context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	m.requests = append(m.requests, req)
	if m.callCount >= len(m.responses) {
		return &llm.ChatResponse{
			Content:    "fallback response",
			StopReason: "end_turn",
		}, nil
	}
	resp := m.responses[m.callCount]
	m.callCount++
	return resp, nil
}

func TestAgent_SimpleResponse(t *testing.T) {
	// Setup memory.
	memDir := t.TempDir()
	store, err := memory.NewFileStore(memDir)
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	store.Write(memory.SectionSoul, "You are a helpful assistant.")
	snapshotter := memory.NewSnapshotter(store)
	snapshotter.Freeze()

	// Setup skills (empty).
	skillDir := t.TempDir()
	skillLdr := skill.NewLoader(skillDir)
	skillLdr.BuildIndex()

	// Setup tools (just file ops).
	reg := tool.NewRegistry()
	for _, t := range tool.FileOps(t.TempDir()) {
		reg.Register(t)
	}

	// Setup mock LLM.
	mock := &mockLLM{
		responses: []*llm.ChatResponse{
			{Content: "Hello! How can I help?", StopReason: "end_turn"},
		},
	}

	// Build agent.
	prompt := agent.NewPromptBuilder(snapshotter, skillLdr, reg)
	a := agent.New(mock, reg, prompt, "test-model", 1024, 10)

	// Run.
	content, _, messages, err := a.RunTurn(context.Background(), nil, "Hi!")
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}

	if content != "Hello! How can I help?" {
		t.Errorf("content = %q", content)
	}
	if len(messages) != 2 { // user + assistant
		t.Errorf("expected 2 messages, got %d", len(messages))
	}
}

func TestAgent_ToolCall(t *testing.T) {
	// Setup memory.
	memDir := t.TempDir()
	store, _ := memory.NewFileStore(memDir)
	store.Write(memory.SectionSoul, "You are an assistant that uses tools.")
	snapshotter := memory.NewSnapshotter(store)
	snapshotter.Freeze()

	// Setup skills.
	skillDir := t.TempDir()
	skillLdr := skill.NewLoader(skillDir)
	skillLdr.BuildIndex()

	// Setup tools.
	workDir := t.TempDir()
	reg := tool.NewRegistry()
	for _, t := range tool.FileOps(workDir) {
		reg.Register(t)
	}

	// Mock LLM: first response = tool call, second = text.
	mock := &mockLLM{
		responses: []*llm.ChatResponse{
			{
				Content: "Let me write that file for you.",
				ToolCalls: []llm.ToolCall{{
					ID:   "toolu_001",
					Name: "write_file",
					Arguments: map[string]any{
						"path":    "hello.txt",
						"content": "Hello, World!",
					},
				}},
				StopReason: "tool_use",
			},
			{
				Content:    "Done! I've written the file.",
				StopReason: "end_turn",
			},
		},
	}

	prompt := agent.NewPromptBuilder(snapshotter, skillLdr, reg)
	a := agent.New(mock, reg, prompt, "test-model", 1024, 10)

	content, _, messages, err := a.RunTurn(context.Background(), nil, "Write hello.txt")
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}

	if content != "Done! I've written the file." {
		t.Errorf("content = %q", content)
	}
	// Should have: user, assistant(tool_call), tool(result), assistant(text)
	if len(messages) != 4 {
		t.Errorf("expected 4 messages, got %d", len(messages))
	}
}

func TestAgent_MaxIterationsSynthesizesAfterToolResult(t *testing.T) {
	memDir := t.TempDir()
	store, _ := memory.NewFileStore(memDir)
	store.Write(memory.SectionSoul, "You are an assistant that uses tools.")
	snapshotter := memory.NewSnapshotter(store)
	snapshotter.Freeze()

	skillDir := t.TempDir()
	skillLdr := skill.NewLoader(skillDir)
	skillLdr.BuildIndex()

	workDir := t.TempDir()
	reg := tool.NewRegistry()
	for _, t := range tool.FileOps(workDir) {
		reg.Register(t)
	}

	mock := &mockLLM{
		responses: []*llm.ChatResponse{
			{
				Content: "I am checking that now.",
				ToolCalls: []llm.ToolCall{{
					ID:   "toolu_001",
					Name: "write_file",
					Arguments: map[string]any{
						"path":    "answer.txt",
						"content": "tool result content",
					},
				}},
				StopReason: "tool_use",
			},
			{
				Content:    "Final answer based on the tool result.",
				StopReason: "end_turn",
			},
		},
	}

	prompt := agent.NewPromptBuilder(snapshotter, skillLdr, reg)
	a := agent.New(mock, reg, prompt, "test-model", 1024, 1)

	content, _, messages, err := a.RunTurn(context.Background(), nil, "Use a tool and answer")
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}

	if content != "Final answer based on the tool result." {
		t.Errorf("content = %q", content)
	}
	if len(messages) != 4 {
		t.Errorf("expected 4 messages, got %d", len(messages))
	}
	if mock.callCount != 2 {
		t.Errorf("expected 2 LLM calls, got %d", mock.callCount)
	}
	if len(mock.requests) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(mock.requests))
	}
	if len(mock.requests[1].Tools) != 0 {
		t.Fatalf("synthesis request should not include tools, got %d", len(mock.requests[1].Tools))
	}
}

func TestAgent_EmptyFinalResponseSynthesizes(t *testing.T) {
	memDir := t.TempDir()
	store, _ := memory.NewFileStore(memDir)
	store.Write(memory.SectionSoul, "You are an assistant.")
	snapshotter := memory.NewSnapshotter(store)
	snapshotter.Freeze()

	skillDir := t.TempDir()
	skillLdr := skill.NewLoader(skillDir)
	skillLdr.BuildIndex()

	reg := tool.NewRegistry()

	mock := &mockLLM{
		responses: []*llm.ChatResponse{
			{
				Reasoning:  "I know the answer.",
				StopReason: "end_turn",
			},
			{
				Content:    "Synthesized final answer.",
				StopReason: "end_turn",
			},
		},
	}

	prompt := agent.NewPromptBuilder(snapshotter, skillLdr, reg)
	a := agent.New(mock, reg, prompt, "test-model", 1024, 10)

	content, reasoning, messages, err := a.RunTurn(context.Background(), nil, "Answer me")
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}

	if content != "Synthesized final answer." {
		t.Errorf("content = %q", content)
	}
	if reasoning != "I know the answer." {
		t.Errorf("reasoning = %q", reasoning)
	}
	if len(messages) != 2 {
		t.Errorf("expected 2 messages, got %d", len(messages))
	}
}

func TestSystemPrompt(t *testing.T) {
	memDir := t.TempDir()
	store, _ := memory.NewFileStore(memDir)
	store.Write(memory.SectionSoul, "You are TestAgent.")
	store.Write(memory.SectionMemory, "Project uses Go.")
	store.Write(memory.SectionUser, "User likes short answers.")
	snapshotter := memory.NewSnapshotter(store)
	snapshotter.Freeze()

	skillDir := t.TempDir()
	skillLdr := skill.NewLoader(skillDir)
	skillLdr.BuildIndex()

	reg := tool.NewRegistry()
	for _, t := range tool.FileOps(t.TempDir()) {
		reg.Register(t)
	}

	prompt := agent.NewPromptBuilder(snapshotter, skillLdr, reg)
	sysPrompt := prompt.Build()

	// Verify key sections are present.
	checks := []string{
		"You are TestAgent",
		"Project uses Go",
		"User likes short answers",
		"read_file",
		"write_file",
		"edit_file",
		"Notes",
	}
	for _, check := range checks {
		if !strings.Contains(sysPrompt, check) {
			t.Errorf("system prompt missing: %q", check)
		}
	}
}
