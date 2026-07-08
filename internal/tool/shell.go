package tool

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/terminus-io/hermitcrab/internal/security"
)

// ---------------------------------------------------------------------------
// run_shell — execute an allowed shell command
// ---------------------------------------------------------------------------

type shellTool struct {
	allowedCmds []string
	timeout     time.Duration
}

// ShellTool creates a shell execution tool with an allowlist of commands.
func ShellTool(allowedCmds []string, timeout time.Duration) Tool {
	return &shellTool{allowedCmds: allowedCmds, timeout: timeout}
}

func (t *shellTool) Name() string { return "run_shell" }
func (t *shellTool) Description() string {
	return "Execute a shell command (allowlisted). Use for git, grep, find, cat, ls, and other safe operations."
}
func (t *shellTool) Parameters() Parameters {
	return Parameters{
		Type: "object",
		Properties: map[string]Property{
			"command":      StrParam("The shell command to execute."),
			"timeout_secs": IntParam("Timeout in seconds (default 30, max 120)."),
		},
		Required: []string{"command"},
	}
}

func (t *shellTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	cmdStr, _ := args["command"].(string)
	if cmdStr == "" {
		return "", fmt.Errorf("command is required")
	}

	// Security check.
	if err := security.ScanCommand(cmdStr); err != nil {
		return fmt.Sprintf("Command blocked: %v", err), nil
	}

	// Allowlist check — extract the base command (first word).
	baseCmd := extractBaseCmd(cmdStr)
	if !t.isAllowed(baseCmd) {
		return fmt.Sprintf("Command '%s' is not in the allowed list. Allowed: %s",
			baseCmd, strings.Join(t.allowedCmds, ", ")), nil
	}

	// Determine timeout.
	timeout := t.timeout
	if ts, ok := args["timeout_secs"].(float64); ok && ts > 0 {
		timeout = time.Duration(ts) * time.Second
		if timeout > 120*time.Second {
			timeout = 120 * time.Second
		}
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Execute.
	cmd := exec.CommandContext(ctx, "sh", "-c", cmdStr)
	cmd.Env = os.Environ()
	for key, value := range RuntimeEnvFromContext(ctx) {
		if strings.TrimSpace(key) != "" && strings.TrimSpace(value) != "" {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	output, err := cmd.CombinedOutput()

	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Sprintf("Command timed out after %v\n%s", timeout, string(output)), nil
	}

	if err != nil {
		return fmt.Sprintf("Command failed (exit: %v)\n%s", err, string(output)), nil
	}

	if len(output) == 0 {
		return "(command executed successfully, no output)", nil
	}
	return string(output), nil
}

func (t *shellTool) isAllowed(cmd string) bool {
	for _, allowed := range t.allowedCmds {
		if cmd == allowed {
			return true
		}
	}
	return false
}

func extractBaseCmd(cmdStr string) string {
	// Handle "cd /tmp && ls" → the meaningful command is after &&
	// For simplicity, take the first word.
	parts := strings.Fields(cmdStr)
	if len(parts) == 0 {
		return ""
	}
	return parts[0]
}
