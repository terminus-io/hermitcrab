// Package openlinkerworker adapts hermitcrab to the OpenLinker native runtime.
package openlinkerworker

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	openlinker "github.com/OpenLinker-ai/openlinker-go"
	"github.com/terminus-io/hermitcrab/internal/app"
	"github.com/terminus-io/hermitcrab/internal/llm"
	"github.com/terminus-io/hermitcrab/internal/memory"
	"github.com/terminus-io/hermitcrab/internal/store"
	"github.com/terminus-io/hermitcrab/internal/tool"
)

const (
	maxSessionMessages = 40
	compactThreshold   = 20
	keepRecentMessages = 10
)

// Agent implements openlinker.NativeTextAgent.
type Agent struct {
	app *app.App
}

// New creates an OpenLinker native-runtime adapter for hermitcrab.
func New(application *app.App) *Agent {
	return &Agent{app: application}
}

// Run handles one OpenLinker runtime assignment.
func (a *Agent) Run(ctx context.Context, input string) (string, error) {
	if a == nil || a.app == nil || a.app.Agent == nil {
		return "", fmt.Errorf("openlinker worker: app is not initialized")
	}

	userText := strings.TrimSpace(input)
	if userText == "" {
		userText = "hello"
	}
	sessionKey := sessionKeyFromContext(ctx)
	ctx = contextWithOpenLinkerRuntimeEnv(ctx)

	slog.Info("openlinker worker: processing",
		"session", sessionKey,
		"text_len", len(userText),
	)

	history := loadHistory(a.app.Store, sessionKey)
	content, _, messages, err := a.app.Agent.RunTurn(ctx, history, userText)
	if err != nil {
		return "", err
	}

	saveHistory(a.app.Store, sessionKey, messages)
	a.maybeCompactHistory(sessionKey)
	if a.app.Nudge != nil {
		a.app.Nudge.AfterTurn(context.Background(), countToolCalls(messages), userText, content, extractToolCalls(messages))
	}

	return content, nil
}

func contextWithOpenLinkerRuntimeEnv(ctx context.Context) context.Context {
	run, ok := openlinker.NativeRunFromContext(ctx)
	if !ok {
		return ctx
	}
	env := map[string]string{
		"OPENLINKER_RUN_ID":   strings.TrimSpace(run.Assignment.RunID),
		"OPENLINKER_AGENT_ID": strings.TrimSpace(run.Assignment.AgentID),
	}
	if run.Assignment.A2A != nil {
		env["OPENLINKER_TRACE_ID"] = strings.TrimSpace(run.Assignment.A2A.TraceID)
		env["OPENLINKER_CONTEXT_ID"] = strings.TrimSpace(run.Assignment.A2A.ProtocolContextID)
	}
	if run.Assignment.Conversation != nil {
		env["OPENLINKER_CONTEXT_ID"] = strings.TrimSpace(run.Assignment.Conversation.ProtocolContextID)
	}
	return tool.ContextWithRuntimeEnv(ctx, env)
}

func sessionKeyFromContext(ctx context.Context) string {
	run, ok := openlinker.NativeRunFromContext(ctx)
	if !ok {
		return "openlinker:standalone"
	}
	if run.Assignment.Conversation != nil {
		for _, value := range []string{
			run.Assignment.Conversation.SessionKey,
			run.Assignment.Conversation.ProtocolContextID,
			run.Assignment.Conversation.RootContextID,
			run.Assignment.Conversation.ID,
		} {
			if key := strings.TrimSpace(value); key != "" {
				return key
			}
		}
	}
	if run.Assignment.A2A != nil {
		for _, value := range []string{
			run.Assignment.A2A.ProtocolContextID,
			run.Assignment.A2A.RootContextID,
			run.Assignment.A2A.ParentContextID,
			run.Assignment.A2A.TraceID,
		} {
			if key := strings.TrimSpace(value); key != "" {
				return key
			}
		}
	}
	if key := strings.TrimSpace(run.Assignment.RunID); key != "" {
		return key
	}
	return "openlinker:unknown"
}

func loadHistory(st *store.Store, sessionID string) []llm.Message {
	if st == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	msgs, err := st.GetMessages(context.Background(), sessionID, maxSessionMessages)
	if err != nil {
		slog.Warn("openlinker worker: load history from store", "err", err)
		return nil
	}
	return msgs
}

func saveHistory(st *store.Store, sessionID string, msgs []llm.Message) {
	if st == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if err := st.SaveMessages(context.Background(), sessionID, msgs); err != nil {
		slog.Warn("openlinker worker: save history to store", "err", err)
	}
}

func (a *Agent) maybeCompactHistory(sessionKey string) {
	if a.app.Store == nil {
		return
	}
	msgs, _ := a.app.Store.GetMessages(context.Background(), sessionKey, 0)
	if len(msgs) <= compactThreshold {
		return
	}

	split := len(msgs) - keepRecentMessages
	oldMsgs := make([]llm.Message, split)
	copy(oldMsgs, msgs[:split])

	recent := msgs[split:]
	if err := a.app.Store.SaveMessages(context.Background(), sessionKey, recent); err != nil {
		slog.Warn("openlinker worker: compact history trim failed", "err", err)
		return
	}

	slog.Info("openlinker worker: compacting history", "session", sessionKey, "summarizing", len(oldMsgs), "keeping", len(recent))
	go a.compactAndStore(sessionKey, oldMsgs)
}

func (a *Agent) compactAndStore(sessionKey string, oldMsgs []llm.Message) {
	summary, err := a.summarizeConversation(oldMsgs)
	if err != nil {
		slog.Warn("openlinker worker: compaction summarization failed", "err", err)
		return
	}
	entry := fmt.Sprintf("[conversation] %s", summary)
	if err := a.app.MemoryStore.AppendEntry(memory.SectionMemory, entry); err != nil {
		slog.Warn("openlinker worker: compaction write memory failed", "err", err)
		return
	}
	if a.app.Snapshotter != nil {
		if _, err := a.app.Snapshotter.Refresh(); err != nil {
			slog.Warn("openlinker worker: compaction refresh memory snapshot failed", "err", err)
		}
	}
	slog.Info("openlinker worker: compaction summary stored", "session", sessionKey, "summary_len", len(summary))
}

func (a *Agent) summarizeConversation(messages []llm.Message) (string, error) {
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

	resp, err := a.app.LLMClient.Chat(context.Background(), &llm.ChatRequest{
		Model:     a.app.Config.LLMModel,
		MaxTokens: 200,
		System:    "Summarize this conversation into ONE concise sentence capturing key facts and decisions. Output ONLY the sentence.",
		Messages:  []llm.Message{{Role: llm.RoleUser, Content: "Summarize:\n" + transcript.String()}},
	})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(resp.Content), nil
}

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

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
