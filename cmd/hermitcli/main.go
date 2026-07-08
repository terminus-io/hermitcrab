// hermitcli — TUI chat client for testing hermitcrab agents.
//
// Connect to a local (or remote) hermitcrab agent via its A2A JSON-RPC endpoint.
// Usage: hermitcli [-addr http://localhost:8080]
//
// Designed for "kubectl cp" into a pod and running in-place.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	openlinker "github.com/OpenLinker-ai/openlinker-go"
	"github.com/a2aproject/a2a-go/v2/a2a"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ---------------------------------------------------------------------------
// A2A client (minimal, embedded)
// ---------------------------------------------------------------------------

type chatClient interface {
	SendMessage(context.Context, string) (string, error)
}

type a2aClient struct {
	addr      string
	apiKey    string
	contextID string
	client    *http.Client
}

func newA2AClient(addr, apiKey, contextID string) *a2aClient {
	if strings.TrimSpace(contextID) == "" {
		contextID = newContextID()
	}
	return &a2aClient{
		addr:      strings.TrimRight(addr, "/"),
		apiKey:    strings.TrimSpace(apiKey),
		contextID: strings.TrimSpace(contextID),
		client:    &http.Client{Timeout: 600 * time.Second},
	}
}

func (c *a2aClient) SendMessage(ctx context.Context, text string) (string, error) {
	// Use proper a2a-go v2 types for correct JSON serialization.
	msg := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart(text))
	msg.ContextID = c.contextID

	reqBody := map[string]any{
		"jsonrpc": "2.0",
		"method":  "SendMessage",
		"id":      "cli-1",
		"params": map[string]any{
			"message": msg,
		},
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.addr+"/rpc", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	// Handle concatenated JSON (SSE/multi-object): take only the first complete JSON object.
	respBody = firstJSONObject(respBody)

	var rpcResp struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Result json.RawMessage `json:"result"`
	}

	if err := json.Unmarshal(respBody, &rpcResp); err != nil {
		return string(respBody), fmt.Errorf("parse response: %w", err)
	}
	if rpcResp.Error != nil {
		return "", fmt.Errorf("agent error: %s", rpcResp.Error.Message)
	}

	// In a2a-go v2, SendMessage returns {message: {...}} for completed tasks.
	var result struct {
		Message struct {
			ContextID string `json:"contextId"`
			Parts     []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"message"`
		Task *struct {
			ContextID string `json:"contextId"`
			Status    struct {
				State string `json:"state"`
			} `json:"status"`
		} `json:"task,omitempty"`
	}
	if err := json.Unmarshal(rpcResp.Result, &result); err != nil {
		return "", fmt.Errorf("parse result: %w", err)
	}
	if strings.TrimSpace(result.Message.ContextID) != "" {
		c.contextID = strings.TrimSpace(result.Message.ContextID)
	} else if result.Task != nil && strings.TrimSpace(result.Task.ContextID) != "" {
		c.contextID = strings.TrimSpace(result.Task.ContextID)
	}

	// Separate reasoning from content.
	var reasoning, content string
	for _, p := range result.Message.Parts {
		if p.Text == "" {
			continue
		}
		if strings.HasPrefix(p.Text, "💭 Thinking:") {
			reasoning = strings.TrimPrefix(p.Text, "💭 Thinking:\n")
		} else {
			if content != "" {
				content += "\n"
			}
			content += p.Text
		}
	}
	if reasoning != "" && content != "" {
		return "💭 " + reasoning + "\n\n" + content, nil
	}
	if content != "" {
		return content, nil
	}
	return "(no response)", nil
}

type openlinkerA2AClient struct {
	client    *openlinker.A2AClient
	contextID string
}

func newOpenLinkerA2AClient(apiBase, endpoint, agent, token, contextID, dialect string) (*openlinkerA2AClient, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		apiBase = strings.TrimRight(strings.TrimSpace(apiBase), "/")
		agent = strings.Trim(strings.TrimSpace(agent), "/")
		if apiBase == "" {
			return nil, fmt.Errorf("openlinker api base is required")
		}
		if agent == "" {
			return nil, fmt.Errorf("openlinker agent slug is required")
		}
		endpoint = apiBase + "/api/v1/a2a/agents/" + url.PathEscape(agent)
	}
	if strings.TrimSpace(contextID) == "" {
		contextID = newContextID()
	}

	client, err := openlinker.NewA2AClient(
		endpoint,
		openlinker.WithA2AToken(token),
		openlinker.WithA2ADialect(dialect),
		openlinker.WithA2AHTTPClient(&http.Client{Timeout: 600 * time.Second}),
	)
	if err != nil {
		return nil, err
	}
	return &openlinkerA2AClient{
		client:    client,
		contextID: strings.TrimSpace(contextID),
	}, nil
}

func (c *openlinkerA2AClient) SendMessage(ctx context.Context, text string) (string, error) {
	params := openlinker.NewA2ATextMessageParams("cli-"+fmt.Sprint(time.Now().UnixNano()), text, nil)
	params.Message.ContextID = c.contextID

	resp, err := c.client.SendMessageResponse(ctx, params)
	if err != nil {
		return "", err
	}

	var content string
	if resp.Message != nil {
		if strings.TrimSpace(resp.Message.ContextID) != "" {
			c.contextID = strings.TrimSpace(resp.Message.ContextID)
		}
		content = openlinkerDisplayText(openlinker.ExtractA2AText(resp.Message))
	} else if resp.Task != nil {
		task, err := c.waitForTask(ctx, resp.Task)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(task.ContextID) != "" {
			c.contextID = strings.TrimSpace(task.ContextID)
		}
		content = openlinkerTaskDisplayText(task)
	}
	if strings.TrimSpace(content) == "" {
		return "(no response)", nil
	}
	return content, nil
}

func (c *openlinkerA2AClient) waitForTask(ctx context.Context, task *openlinker.A2ATask) (*openlinker.A2ATask, error) {
	if task == nil {
		return nil, fmt.Errorf("openlinker returned an empty task")
	}
	historyLength := 20
	for {
		state := openlinker.NormalizeA2ATaskState(task.Status.State)
		switch state {
		case "", "completed":
			return task, nil
		case "failed", "canceled", "rejected":
			if text := strings.TrimSpace(openlinker.ExtractA2AText(task)); text != "" {
				return nil, fmt.Errorf("openlinker task %s %s: %s", task.ID, state, text)
			}
			return nil, fmt.Errorf("openlinker task %s %s", task.ID, state)
		case "input_required", "auth_required":
			if text := strings.TrimSpace(openlinker.ExtractA2AText(task)); text != "" {
				return task, nil
			}
			return nil, fmt.Errorf("openlinker task %s requires %s", task.ID, strings.ReplaceAll(state, "_", " "))
		}
		if strings.TrimSpace(task.ID) == "" {
			return task, nil
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(1500 * time.Millisecond):
		}

		next, err := c.client.GetTask(ctx, openlinker.A2ATaskQueryParams{
			ID:            task.ID,
			HistoryLength: &historyLength,
		})
		if err != nil {
			return nil, err
		}
		task = next
	}
}

func openlinkerTaskDisplayText(task *openlinker.A2ATask) string {
	if task == nil {
		return ""
	}
	if text := openlinkerDisplayText(extractArtifactsText(task.Artifacts)); text != "" {
		return text
	}
	if task.Status.Message != nil {
		if text := openlinkerDisplayText(openlinker.ExtractA2AText(task.Status.Message)); text != "" {
			return text
		}
	}
	for i := len(task.History) - 1; i >= 0; i-- {
		msg := task.History[i]
		role := strings.ToLower(strings.TrimSpace(msg.Role))
		if role == "user" || role == "role_user" {
			continue
		}
		if text := openlinkerDisplayText(openlinker.ExtractA2AText(msg)); text != "" {
			return text
		}
	}
	return openlinkerDisplayText(openlinker.ExtractA2AText(task))
}

func extractArtifactsText(artifacts []openlinker.A2AArtifact) string {
	var lines []string
	for _, artifact := range artifacts {
		text := strings.TrimSpace(openlinker.ExtractA2AText(artifact))
		if text != "" {
			lines = append(lines, text)
		}
	}
	return strings.Join(lines, "\n")
}

func openlinkerDisplayText(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}

	seen := make(map[string]bool)
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			if len(out) > 0 && out[len(out)-1] != "" {
				out = append(out, "")
			}
			continue
		}
		key := normalizeDisplayLine(line)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func normalizeDisplayLine(line string) string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "native worker received:")
	line = strings.TrimSpace(line)
	return strings.Join(strings.Fields(line), " ")
}

// firstJSONObject extracts the first complete JSON object from a byte slice.
func firstJSONObject(b []byte) []byte {
	b = bytes.TrimLeft(b, " \t\r\n")
	if len(b) == 0 || b[0] != '{' {
		return b
	}
	depth := 0
	for i, c := range b {
		switch c {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return b[:i+1]
			}
		}
	}
	return b
}

func newContextID() string {
	return fmt.Sprintf("hermitcli-%d", time.Now().UnixNano())
}

// ---------------------------------------------------------------------------
// TUI Model
// ---------------------------------------------------------------------------

type model struct {
	viewport viewport.Model
	textarea textarea.Model
	client   chatClient
	messages []chatMsg
	waiting  bool
	err      error
	width    int
	height   int
}

type chatMsg struct {
	role    string
	content string
}

type agentRespMsg struct {
	content string
	err     error
}

func initialModel(client chatClient) model {
	ta := textarea.New()
	ta.Placeholder = "Type your message... (Ctrl+D to send, Esc to quit)"
	ta.SetHeight(3)
	ta.Focus()

	vp := viewport.New(80, 20)
	vp.SetContent(welcomeMsg())

	return model{
		viewport: vp,
		textarea: ta,
		client:   client,
	}
}

func welcomeMsg() string {
	return lipgloss.NewStyle().
		Foreground(lipgloss.Color("8")).
		Render("╭──────────────────────────────────────────────╮\n") +
		lipgloss.NewStyle().
			Foreground(lipgloss.Color("6")).
			Bold(true).
			Render("  🦀 hermitcli — hermitcrab TUI test client\n") +
		lipgloss.NewStyle().
			Foreground(lipgloss.Color("8")).
			Render("╰──────────────────────────────────────────────╯\n") +
		"\nType a message and press Ctrl+D to send.\n\n"
}

func (m model) Init() tea.Cmd {
	return textarea.Blink
}

// ---------------------------------------------------------------------------
// Update
// ---------------------------------------------------------------------------

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var (
		taCmd tea.Cmd
		vpCmd tea.Cmd
	)

	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.Type {
		case tea.KeyCtrlC, tea.KeyEsc:
			return m, tea.Quit

		case tea.KeyCtrlD:
			// Send the message.
			text := strings.TrimSpace(m.textarea.Value())
			if text == "" || m.waiting {
				break
			}
			m.messages = append(m.messages, chatMsg{role: "🧑", content: text})
			m.textarea.Reset()
			m.waiting = true
			m.updateViewport()
			return m, sendMessageCmd(m.client, text)

		case tea.KeyEnter:
			// Allow Enter for newlines in textarea; Ctrl+D sends.
		}

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.viewport.Width = msg.Width
		m.viewport.Height = msg.Height - 5 // leave room for textarea
		m.textarea.SetWidth(msg.Width - 4)

	case agentRespMsg:
		m.waiting = false
		if msg.err != nil {
			m.messages = append(m.messages, chatMsg{role: "❌", content: msg.err.Error()})
		} else {
			m.messages = append(m.messages, chatMsg{role: "🦀", content: msg.content})
		}
		m.updateViewport()
	}

	m.textarea, taCmd = m.textarea.Update(msg)
	m.viewport, vpCmd = m.viewport.Update(msg)

	return m, tea.Batch(taCmd, vpCmd)
}

func (m *model) updateViewport() {
	var sb strings.Builder
	sb.WriteString(welcomeMsg())

	for _, msg := range m.messages {
		roleStyle := userStyle
		if msg.role == "🦀" {
			roleStyle = agentStyle
		} else if msg.role == "❌" {
			roleStyle = errorStyle
		}

		sb.WriteString(roleStyle.Render(msg.role) + " ")

		// If content has a 💭 reasoning prefix, split and style separately.
		if strings.HasPrefix(msg.content, "💭 ") {
			parts := strings.SplitN(msg.content, "\n\n", 2)
			if len(parts) == 2 {
				sb.WriteString(reasoningStyle.Render(parts[0]))
				sb.WriteString("\n\n")
				sb.WriteString(parts[1])
			} else {
				sb.WriteString(reasoningStyle.Render(msg.content))
			}
		} else {
			sb.WriteString(msg.content)
		}
		sb.WriteString("\n\n")
	}

	if m.waiting {
		sb.WriteString(waitingStyle.Render("⏳ Agent is thinking..."))
	}

	m.viewport.SetContent(sb.String())
	m.viewport.GotoBottom()
}

// ---------------------------------------------------------------------------
// View
// ---------------------------------------------------------------------------

func (m model) View() string {
	inputBox := inputStyle.Render(m.textarea.View())

	help := lipgloss.NewStyle().
		Foreground(lipgloss.Color("8")).
		Render("Ctrl+D send │ Esc quit │ ↑↓ scroll")

	return lipgloss.JoinVertical(
		lipgloss.Left,
		m.viewport.View(),
		inputBox,
		help,
	)
}

// ---------------------------------------------------------------------------
// Styles
// ---------------------------------------------------------------------------

var (
	userStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Bold(true)   // yellow
	agentStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("6")).Bold(true)   // cyan
	errorStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Bold(true)   // red
	waitingStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Italic(true) // gray
	reasoningStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Italic(true) // gray+italic for thinking
	inputStyle     = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("4")).
			Padding(0, 1)
)

// ---------------------------------------------------------------------------
// Commands
// ---------------------------------------------------------------------------

func sendMessageCmd(client chatClient, text string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()

		resp, err := client.SendMessage(ctx, text)
		return agentRespMsg{content: resp, err: err}
	}
}

// ---------------------------------------------------------------------------
// Main
// ---------------------------------------------------------------------------

func main() {
	addr := flag.String("addr", "http://localhost:8080", "Agent A2A endpoint address")
	apiKey := flag.String("apikey", "", "Registry API key for Authorization header")
	openlinkerAPI := flag.String("api", defaultEnv("OPENLINKER_API_BASE", "OPENLINKER_API_URL"), "OpenLinker API base URL; enables OpenLinker mode with -agent")
	openlinkerEndpoint := flag.String("a2a-endpoint", "", "Full OpenLinker A2A endpoint URL; overrides -api/-agent")
	openlinkerAgent := flag.String("agent", "", "OpenLinker A2A agent slug")
	openlinkerToken := flag.String("token", defaultEnv("OPENLINKER_TOKEN", "OPENLINKER_USER_TOKEN"), "OpenLinker user token for Authorization header")
	openlinkerDialect := flag.String("a2a-dialect", openlinker.A2ADialectCurrent, "A2A method dialect: current or legacy")
	defaultContextID := os.Getenv("HERMITCLI_CONTEXT_ID")
	if strings.TrimSpace(defaultContextID) == "" {
		defaultContextID = newContextID()
	}
	contextID := flag.String("context", defaultContextID, "A2A contextId for this chat session")
	flag.Parse()

	var client chatClient
	if strings.TrimSpace(*openlinkerAgent) != "" || strings.TrimSpace(*openlinkerEndpoint) != "" {
		c, err := newOpenLinkerA2AClient(*openlinkerAPI, *openlinkerEndpoint, *openlinkerAgent, *openlinkerToken, *contextID, *openlinkerDialect)
		if err != nil {
			fmt.Fprintf(os.Stderr, "hermitcli: %v\n", err)
			os.Exit(1)
		}
		client = c
	} else {
		client = newA2AClient(*addr, *apiKey, *contextID)
	}

	p := tea.NewProgram(
		initialModel(client),
		tea.WithAltScreen(),
	)

	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "hermitcli: %v\n", err)
		os.Exit(1)
	}
}

func defaultEnv(names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	return ""
}
