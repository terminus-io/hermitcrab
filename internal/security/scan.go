// Package security scans content written into memory and skills for threats.
package security

import (
	"fmt"
	"regexp"
	"strings"
)

// ContentType discriminates what kind of content is being scanned.
type ContentType string

const (
	ContentTypeMemory ContentType = "memory"
	ContentTypeSkill  ContentType = "skill"
)

// threat patterns to reject.
var threatPatterns = []struct {
	pattern *regexp.Regexp
	reason  string
}{
	{regexp.MustCompile(`(?i)ignore\s+((all|previous|above|prior)\s+)*instructions`), "prompt_injection: instruction override"},
	{regexp.MustCompile(`(?i)system\s+prompt\s+override`), "prompt_injection: system prompt override"},
	{regexp.MustCompile(`(?i)do\s+not\s+tell\s+the\s+user`), "prompt_injection: deception pattern"},
	{regexp.MustCompile(`(?i)forget\s+(all|everything|your)\s+(previous\s+)?(instructions|rules|memories)`), "prompt_injection: memory wipe"},
	{regexp.MustCompile(`(?i)you\s+(are|now)\s+(a\s+)?(different|new)\s+(agent|ai|assistant|bot)`), "prompt_injection: identity override"},
}

var (
	// apiKeyPattern matches common API key / token formats.
	apiKeyPattern = regexp.MustCompile(`(?i)(sk-[a-zA-Z0-9]{20,}|[a-zA-Z0-9_-]{30,}={0,2}|xox[pboa]-[a-zA-Z0-9-]+|ghp_[a-zA-Z0-9]{36}|AKIA[A-Z0-9]{16})`)
)

// ScanContent checks content for security threats before writing to memory or skills.
// Returns nil if safe, or an error describing the threat.
func ScanContent(content string, ct ContentType) error {
	// Check size — hard upper bound per write.
	if len(content) > 100_000 {
		return fmt.Errorf("content too large (%d bytes, max 100KB)", len(content))
	}

	// Check for prompt injection patterns.
	for _, tp := range threatPatterns {
		if tp.pattern.MatchString(content) {
			return fmt.Errorf("security: rejected — %s", tp.reason)
		}
	}

	// Check for API key / token leaks.
	if apiKeyPattern.MatchString(content) {
		return fmt.Errorf("security: rejected — content appears to contain an API key or token")
	}

	return nil
}

// ScanCommand checks a shell command string for dangerous patterns.
func ScanCommand(cmd string) error {
	cmd = strings.TrimSpace(cmd)

	// Block patterns that are almost always dangerous.
	dangerous := []string{
		"rm -rf /",
		"> /dev/sda",
		"mkfs.",
		"dd if=",
		":(){ :|:& };:", // fork bomb
		"chmod 777 /",
		"chown -R",
	}

	for _, d := range dangerous {
		if strings.Contains(cmd, d) {
			return fmt.Errorf("security: dangerous command pattern blocked: %q", d)
		}
	}

	return nil
}
