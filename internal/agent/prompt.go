package agent

import (
	"fmt"
	"strings"
	"time"

	"github.com/terminus-io/hermitcrab/internal/memory"
	"github.com/terminus-io/hermitcrab/internal/skill"
	"github.com/terminus-io/hermitcrab/internal/tool"
)

// PromptBuilder assembles the system prompt from memory, skills, and tools.
type PromptBuilder struct {
	memory   *memory.Snapshotter
	skillLdr *skill.Loader
	toolReg  *tool.Registry
}

// NewPromptBuilder creates a PromptBuilder.
func NewPromptBuilder(mem *memory.Snapshotter, sl *skill.Loader, tr *tool.Registry) *PromptBuilder {
	return &PromptBuilder{memory: mem, skillLdr: sl, toolReg: tr}
}

// Build constructs the full system prompt string.
func (pb *PromptBuilder) Build() string {
	var b strings.Builder

	snap := pb.memory.Snapshot()
	sections := pb.memory.BuildPromptSections(snap)

	// ---------------------------------------------------------------
	// 1. SOUL — agent identity (highest priority, first in context)
	// ---------------------------------------------------------------
	if sections.Soul != "" {
		b.WriteString(cleanSection(sections.Soul))
		b.WriteString("\n")
	}

	// ---------------------------------------------------------------
	// 2. Current time context
	// ---------------------------------------------------------------
	b.WriteString("## Current Time\n")
	b.WriteString(time.Now().UTC().Format(time.RFC3339))
	b.WriteString(" (UTC)\n\n")

	// ---------------------------------------------------------------
	// 3. Tools
	// ---------------------------------------------------------------
	b.WriteString("## Tools\n")
	b.WriteString("You have the following tools available. Use them to help the user.\n")
	b.WriteString("When you need to use a tool, call it with the appropriate arguments.\n")
	b.WriteString("After receiving tool results, continue your response to the user.\n\n")

	for _, t := range pb.toolReg.List() {
		b.WriteString(fmt.Sprintf("- **%s**: %s\n", t.Name(), t.Description()))
	}
	b.WriteString("\n")

	// ---------------------------------------------------------------
	// 4. Skills index (lightweight — names and descriptions only)
	// ---------------------------------------------------------------
	idx := pb.skillLdr.Index()
	if idx != nil && idx.Len() > 0 {
		b.WriteString("## Available Skills\n")
		b.WriteString("You have the following reusable skills. Use `get_skill` to load full instructions when a trigger matches.\n\n")
		for _, s := range idx.Skills {
			triggers := strings.Join(s.Triggers, ", ")
			b.WriteString(fmt.Sprintf("- **%s**: %s", s.Name, s.Description))
			if triggers != "" {
				b.WriteString(fmt.Sprintf(" (triggers: %s)", triggers))
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	// ---------------------------------------------------------------
	// 5. Memory — project facts and conventions
	// ---------------------------------------------------------------
	if sections.Memory != "" {
		b.WriteString("## Environment & Project Context\n")
		b.WriteString(cleanSection(sections.Memory))
		b.WriteString("\n")
	}

	// ---------------------------------------------------------------
	// 6. User profile — preferences and style
	// ---------------------------------------------------------------
	if sections.User != "" {
		b.WriteString("## User Preferences\n")
		b.WriteString(cleanSection(sections.User))
		b.WriteString("\n")
	}

	// ---------------------------------------------------------------
	// 7. Memory management instructions
	// ---------------------------------------------------------------
	b.WriteString("## Notes\n")
	b.WriteString("- Memory and user profile are already in your context above — no need to call read_memory.\n")
	b.WriteString("- You can call write_memory to persist new facts, but a background process also handles this.\n")
	b.WriteString("- You are in an ongoing session. Messages build on each other.\n")

	return b.String()
}

// cleanSection prepares a memory section for the system prompt.
// It strips markdown comments and trims whitespace.
func cleanSection(s string) string {
	s = stripMarkdownComments(s)
	s = strings.TrimSpace(s)

	// If the content is just a header line (e.g., "# Memory"), treat as empty.
	lines := strings.Split(s, "\n")
	nonHeaderLines := 0
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			nonHeaderLines++
		}
	}
	if nonHeaderLines == 0 {
		return ""
	}
	return s
}

// stripMarkdownComments removes HTML comment blocks (<!-- ... -->) from content.
func stripMarkdownComments(s string) string {
	var result strings.Builder
	i := 0
	for i < len(s) {
		if i+4 <= len(s) && s[i:i+4] == "<!--" {
			// Find closing -->
			end := strings.Index(s[i:], "-->")
			if end >= 0 {
				i += end + 3
				continue
			}
		}
		result.WriteByte(s[i])
		i++
	}
	return result.String()
}
