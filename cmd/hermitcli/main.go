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
	"os"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/lipgloss"
)

// ---------------------------------------------------------------------------
// A2A client (minimal, embedded)
// ---------------------------------------------------------------------------

type a2aClient struct {
	addr   string
	client *http.Client
}

func newA2AClient(addr string) *a2aClient {
	return &a2aClient{
		addr:   strings.TrimRight(addr, "/"),
		client: &http.Client{Timeout: 600 * time.Second},
	}
}

func (c *a2aClient) SendMessage(ctx context.Context, text string) (string, error) {
	// Use proper a2a-go v2 types for correct JSON serialization.
	msg := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart(text))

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

	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	var rpcResp struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(respBody, &rpcResp); err != nil {
		return "", fmt.Errorf("parse response: %w", err)
	}
	if rpcResp.Error != nil {
		return "", fmt.Errorf("agent error: %s", rpcResp.Error.Message)
	}

	// In a2a-go v2, SendMessage returns {message: {...}} for completed tasks.
	var result struct {
		Message struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"message"`
		Task *struct {
			Status struct {
				State string `json:"state"`
			} `json:"status"`
		} `json:"task,omitempty"`
	}
	if err := json.Unmarshal(rpcResp.Result, &result); err != nil {
		return "", fmt.Errorf("parse result: %w", err)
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

// ---------------------------------------------------------------------------
// TUI Model
// ---------------------------------------------------------------------------

type model struct {
	viewport  viewport.Model
	textarea  textarea.Model
	client    *a2aClient
	messages  []chatMsg
	waiting   bool
	err       error
	width     int
	height    int
}

type chatMsg struct {
	role    string
	content string
}

type agentRespMsg struct {
	content string
	err     error
}

func initialModel(addr string) model {
	ta := textarea.New()
	ta.Placeholder = "Type your message... (Ctrl+D to send, Esc to quit)"
	ta.SetHeight(3)
	ta.Focus()

	vp := viewport.New(80, 20)
	vp.SetContent(welcomeMsg())

	return model{
		viewport: vp,
		textarea: ta,
		client:   newA2AClient(addr),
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
	userStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Bold(true)  // yellow
	agentStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("6")).Bold(true)  // cyan
	errorStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Bold(true)  // red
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

func sendMessageCmd(client *a2aClient, text string) tea.Cmd {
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
	flag.Parse()

	p := tea.NewProgram(
		initialModel(*addr),
		tea.WithAltScreen(),
	)

	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "hermitcli: %v\n", err)
		os.Exit(1)
	}
}
