package a2a

import (
	"context"
	"fmt"
	"iter"
	"log/slog"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"

	"github.com/terminus-io/hermitcrab/internal/agent"
	"github.com/terminus-io/hermitcrab/internal/llm"
	"github.com/terminus-io/hermitcrab/internal/memory"
	"github.com/terminus-io/hermitcrab/internal/nudge"
	"github.com/terminus-io/hermitcrab/internal/registry"
	"github.com/terminus-io/hermitcrab/internal/skill"
	"github.com/terminus-io/hermitcrab/internal/store"
)

const (
	maxSessionMessages = 40
	compactThreshold   = 20
	keepRecentMessages = 10
)

// AgentExecutor implements a2asrv.AgentExecutor with SQLite-backed session history.
type AgentExecutor struct {
	agent       *agent.Agent
	llmClient   llm.Client
	skillLdr    *skill.Loader
	memStore    *memory.FileStore
	snapshotter *memory.Snapshotter
	store       *store.Store // SQLite for session persistence
	registryURL string
	agentURL    string
	nudge       *nudge.Engine
}

var _ a2asrv.AgentExecutor = (*AgentExecutor)(nil)

func NewAgentExecutor(ag *agent.Agent, llmClient llm.Client, sl *skill.Loader, ms *memory.FileStore,
	st *store.Store, registryURL, agentURL string, ne *nudge.Engine, snapshotter ...*memory.Snapshotter) *AgentExecutor {
	var snap *memory.Snapshotter
	if len(snapshotter) > 0 {
		snap = snapshotter[0]
	}
	return &AgentExecutor{
		agent:       ag,
		llmClient:   llmClient,
		skillLdr:    sl,
		memStore:    ms,
		snapshotter: snap,
		store:       st,
		registryURL: registryURL,
		agentURL:    agentURL,
		nudge:       ne,
	}
}

func (e *AgentExecutor) Execute(ctx context.Context, execCtx *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		userText := extractText(execCtx.Message)
		if userText == "" {
			yield(nil, nil)
			return
		}

		sessionKey := execCtx.ContextID
		if sessionKey == "" {
			sessionKey = string(execCtx.TaskID)
		}

		slog.Info("agent executor: processing",
			"task_id", execCtx.TaskID,
			"session", sessionKey,
			"text_len", len(userText),
		)

		// Load history from SQLite.
		history := loadHistory(e.store, sessionKey)

		content, reasoning, messages, err := e.agent.RunTurn(ctx, history, userText)
		if err != nil {
			slog.Error("agent executor: agent error", "err", err)
			yield(a2a.NewMessage(a2a.MessageRoleAgent,
				a2a.NewTextPart("Agent error: "+err.Error())), nil)
			return
		}

		// Persist to SQLite.
		saveHistory(e.store, sessionKey, messages)

		// Response parts.
		var parts []*a2a.Part
		if reasoning != "" {
			parts = append(parts, a2a.NewTextPart("\U0001F4AD "+reasoning))
		}
		parts = append(parts, a2a.NewTextPart(content))
		yield(a2a.NewMessage(a2a.MessageRoleAgent, parts...), nil)

		// Post-response hooks.
		e.maybeCompactHistory(sessionKey)
		e.maybeSyncRegistry()
		if e.nudge != nil {
			toolCallCount := countToolCalls(messages)
			toolDescs := extractToolCalls(messages)
			e.nudge.AfterTurn(context.Background(), toolCallCount, userText, content, toolDescs)
		}
	}
}

func (e *AgentExecutor) Cancel(ctx context.Context, execCtx *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		slog.Info("agent executor: canceling", "task_id", execCtx.TaskID)
		yield(a2a.NewMessage(a2a.MessageRoleAgent,
			a2a.NewTextPart("Task canceled by user.")), nil)
	}
}

// ---------------------------------------------------------------------------
// SQLite-backed history
// ---------------------------------------------------------------------------

func loadHistory(st *store.Store, sessionID string) []llm.Message {
	if st == nil {
		return nil
	}
	msgs, err := st.GetMessages(context.Background(), sessionID, maxSessionMessages)
	if err != nil {
		slog.Warn("load history from store", "err", err)
		return nil
	}
	return msgs
}

func saveHistory(st *store.Store, sessionID string, msgs []llm.Message) {
	if st == nil {
		return
	}
	if err := st.SaveMessages(context.Background(), sessionID, msgs); err != nil {
		slog.Warn("save history to store", "err", err)
	}
}

// ---------------------------------------------------------------------------
// Compaction
// ---------------------------------------------------------------------------

func (e *AgentExecutor) maybeCompactHistory(sessionKey string) {
	if e.store == nil {
		return
	}
	msgs, _ := e.store.GetMessages(context.Background(), sessionKey, 0)
	if len(msgs) <= compactThreshold {
		return
	}

	split := len(msgs) - keepRecentMessages
	oldMsgs := make([]llm.Message, split)
	copy(oldMsgs, msgs[:split])

	// Trim to recent messages in store.
	recent := msgs[split:]
	e.store.SaveMessages(context.Background(), sessionKey, recent)

	slog.Info("compacting history", "session", sessionKey, "summarizing", len(oldMsgs), "keeping", len(recent))
	go e.compactAndStore(sessionKey, oldMsgs)
}

func (e *AgentExecutor) compactAndStore(sessionKey string, oldMsgs []llm.Message) {
	summary, err := e.summarizeConversation(oldMsgs)
	if err != nil {
		slog.Warn("compaction: summarization failed", "err", err)
		return
	}
	entry := fmt.Sprintf("[conversation] %s", summary)
	if err := e.memStore.AppendEntry(memory.SectionMemory, entry); err != nil {
		slog.Warn("compaction: write memory failed", "err", err)
		return
	}
	if e.snapshotter != nil {
		if _, err := e.snapshotter.Refresh(); err != nil {
			slog.Warn("compaction: refresh memory snapshot failed", "err", err)
		}
	}
	slog.Info("compaction: summary stored", "session", sessionKey, "summary_len", len(summary))
}

func (e *AgentExecutor) summarizeConversation(messages []llm.Message) (string, error) {
	var transcript strings.Builder
	for _, msg := range messages {
		switch msg.Role {
		case llm.RoleUser:
			transcript.WriteString("User: " + truncateStr(msg.Content, 300) + "\n")
		case llm.RoleAssistant:
			if msg.Content != "" {
				transcript.WriteString("Assistant: " + truncateStr(msg.Content, 300) + "\n")
			}
			for _, tc := range msg.ToolCalls {
				transcript.WriteString(fmt.Sprintf("  [tool: %s]\n", tc.Name))
			}
		}
	}
	if transcript.Len() == 0 {
		return "", fmt.Errorf("no content to summarize")
	}

	resp, err := e.llmClient.Chat(context.Background(), &llm.ChatRequest{
		Model:     "claude-sonnet-4-20250514",
		MaxTokens: 200,
		System:    "Summarize this conversation into ONE concise sentence capturing key facts and decisions. Output ONLY the sentence.",
		Messages:  []llm.Message{{Role: llm.RoleUser, Content: "Summarize:\n" + transcript.String()}},
	})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(resp.Content), nil
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// ---------------------------------------------------------------------------
// Registry
// ---------------------------------------------------------------------------

func (e *AgentExecutor) maybeSyncRegistry() {
	if e.registryURL == "" || e.skillLdr == nil || !e.skillLdr.IsDirty() {
		return
	}
	go func() {
		e.skillLdr.ClearDirty()
		info := registry.AgentInfo{
			Name: AgentName, Description: AgentDescription, Version: AgentVersion,
			URL: e.agentURL, Skills: collectSkillInfos(e.skillLdr),
			Tags: []string{"ai", "llm", "agent"}, Streaming: true, ProtocolVersion: "1.0",
		}
		if err := registry.Sync(context.Background(), e.registryURL, info); err != nil {
			slog.Warn("registry sync failed", "err", err)
		}
	}()
}

func collectSkillInfos(sl *skill.Loader) []registry.SkillInfo {
	var skills []registry.SkillInfo
	if idx := sl.Index(); idx != nil {
		for _, s := range idx.Skills {
			skills = append(skills, registry.SkillInfo{ID: s.Name, Name: s.Name, Description: s.Description})
		}
	}
	return skills
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func countToolCalls(messages []llm.Message) int {
	count := 0
	for _, msg := range messages {
		if len(msg.ToolCalls) > 0 {
			count++
		}
	}
	return count
}

func extractToolCalls(messages []llm.Message) []string {
	var calls []string
	for _, msg := range messages {
		for _, tc := range msg.ToolCalls {
			calls = append(calls, fmt.Sprintf("%s(%v)", tc.Name, summarizeArgs(tc.Arguments)))
		}
	}
	return calls
}

func summarizeArgs(args map[string]any) string {
	parts := make([]string, 0, len(args))
	for k, v := range args {
		s := fmt.Sprintf("%v", v)
		if len(s) > 40 {
			s = s[:40] + "..."
		}
		parts = append(parts, k+"="+s)
	}
	return strings.Join(parts, ", ")
}

func extractText(msg *a2a.Message) string {
	if msg == nil {
		return ""
	}
	for _, part := range msg.Parts {
		if text := part.Text(); text != "" {
			return text
		}
	}
	return ""
}
