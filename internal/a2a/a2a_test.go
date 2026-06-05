package a2a_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	a2asdk "github.com/a2aproject/a2a-go/v2/a2a"

	"github.com/terminus-io/hermitcrab/internal/a2a"
	"github.com/terminus-io/hermitcrab/internal/agent"
	"github.com/terminus-io/hermitcrab/internal/llm"
	"github.com/terminus-io/hermitcrab/internal/memory"
	"github.com/terminus-io/hermitcrab/internal/skill"
	"github.com/terminus-io/hermitcrab/internal/tool"
)

// mockLLM returns a canned response.
type mockLLM struct{}

func (m *mockLLM) Chat(ctx context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	return &llm.ChatResponse{
		Content:    "Hello from hermitcrab!",
		StopReason: "end_turn",
	}, nil
}

func setupTestServer(t *testing.T) http.Handler {
	t.Helper()

	// Memory.
	store, _ := memory.NewFileStore(t.TempDir())
	store.Write(memory.SectionSoul, "You are a test agent.")
	snapshotter := memory.NewSnapshotter(store)
	snapshotter.Freeze()

	// Skills.
	skillLdr := skill.NewLoader(t.TempDir())
	skillLdr.BuildIndex()

	// Tools.
	reg := tool.NewRegistry()
	for _, tl := range tool.FileOps(t.TempDir()) {
		reg.Register(tl)
	}

	// Agent with mock LLM.
	prompt := agent.NewPromptBuilder(snapshotter, skillLdr, reg)
	ag := agent.New(&mockLLM{}, reg, prompt, "test-model", 1024, 10)

	// A2A server.
	executor := a2a.NewAgentExecutor(ag, &mockLLM{}, skillLdr, store, nil, "", "", nil)
	srv := a2a.NewServer("http://localhost:8080", executor, skillLdr)
	return srv.Handler()
}

func TestAgentCard(t *testing.T) {
	handler := setupTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/.well-known/agent-card.json", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var card a2asdk.AgentCard
	if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil {
		t.Fatalf("parse agent card: %v", err)
	}
	if card.Name != "hermitcrab" {
		t.Errorf("name = %q", card.Name)
	}
}

func TestSendMessage(t *testing.T) {
	handler := setupTestServer(t)

	// Build a proper a2a-go v2 message.
	msg := a2asdk.NewMessage(a2asdk.MessageRoleUser, a2asdk.NewTextPart("Hello!"))

	reqBody := map[string]any{
		"jsonrpc": "2.0",
		"method":  "SendMessage",
		"id":      "1",
		"params": map[string]any{
			"message": msg,
		},
	}
	body, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPost, "/rpc", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var rpcResp struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rpcResp); err != nil {
		t.Fatalf("parse rpc response: %v", err)
	}
	if rpcResp.Error != nil {
		t.Fatalf("rpc error: %+v", rpcResp.Error)
	}

	// In a2a-go v2, SendMessage returns {message: {...}} when the task completes.
	var result struct {
		Message struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
			Role string `json:"role"`
		} `json:"message"`
	}
	if err := json.Unmarshal(rpcResp.Result, &result); err != nil {
		t.Fatalf("parse result: %v", err)
	}
	if result.Message.Role != "ROLE_AGENT" {
		t.Errorf("expected ROLE_AGENT, got %q", result.Message.Role)
	}
	if len(result.Message.Parts) == 0 || result.Message.Parts[0].Text == "" {
		t.Error("expected text in response parts")
	}
}
