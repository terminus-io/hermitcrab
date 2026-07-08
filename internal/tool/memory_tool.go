package tool

import (
	"context"
	"fmt"
	"strings"

	"github.com/terminus-io/hermitcrab/internal/memory"
)

// ---------------------------------------------------------------------------
// Memory tools — expose memory read/write to the agent
// ---------------------------------------------------------------------------

// MemoryTools returns tools for memory management, backed by the memory FileStore.
func MemoryTools(store *memory.FileStore, snapshotters ...*memory.Snapshotter) []Tool {
	var snapshotter *memory.Snapshotter
	if len(snapshotters) > 0 {
		snapshotter = snapshotters[0]
	}
	return []Tool{
		&readMemoryTool{store: store},
		&writeMemoryTool{store: store, snapshotter: snapshotter},
	}
}

// --- read_memory ---

type readMemoryTool struct{ store *memory.FileStore }

func (t *readMemoryTool) Name() string { return "read_memory" }
func (t *readMemoryTool) Description() string {
	return "Read the content of a memory section (memory, user, or soul)."
}
func (t *readMemoryTool) Parameters() Parameters {
	return Parameters{
		Type: "object",
		Properties: map[string]Property{
			"section": {
				Type:        "string",
				Description: "Which memory section to read: 'memory', 'user', or 'soul'.",
				Enum:        []string{"memory", "user", "soul"},
			},
		},
		Required: []string{"section"},
	}
}

func (t *readMemoryTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	section, _ := args["section"].(string)

	content, err := t.store.Read(memory.Section(section))
	if err != nil {
		return fmt.Sprintf("Error reading memory: %v", err), nil
	}

	if content == "" {
		return fmt.Sprintf("Memory section '%s' is empty.", section), nil
	}

	// List entries for better readability.
	entries, _ := t.store.ListEntries(memory.Section(section))

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("# %s\n\n", strings.ToUpper(section)))
	for _, e := range entries {
		sb.WriteString(fmt.Sprintf("%d: %s\n", e.Index, e.Content))
	}
	return sb.String(), nil
}

// --- write_memory ---

type writeMemoryTool struct {
	store       *memory.FileStore
	snapshotter *memory.Snapshotter
}

func (t *writeMemoryTool) Name() string { return "write_memory" }
func (t *writeMemoryTool) Description() string {
	return "Add a new entry to a memory section. Use to remember facts, conventions, or user preferences."
}
func (t *writeMemoryTool) Parameters() Parameters {
	return Parameters{
		Type: "object",
		Properties: map[string]Property{
			"section": {
				Type:        "string",
				Description: "Which memory section to write to: 'memory' or 'user'. (soul is read-only)",
				Enum:        []string{"memory", "user"},
			},
			"entry": StrParam("The entry to add — a single declarative fact about the environment or user."),
		},
		Required: []string{"section", "entry"},
	}
}

func (t *writeMemoryTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	section, _ := args["section"].(string)
	entry, _ := args["entry"].(string)

	if section == string(memory.SectionSoul) {
		return "The 'soul' section is read-only. Only 'memory' and 'user' can be modified.", nil
	}

	if err := t.store.AppendEntry(memory.Section(section), entry); err != nil {
		return fmt.Sprintf("Error writing to memory: %v", err), nil
	}
	if t.snapshotter != nil {
		if _, err := t.snapshotter.Refresh(); err != nil {
			return fmt.Sprintf("Entry added to %s, but refreshing memory snapshot failed: %v", section, err), nil
		}
	}

	return fmt.Sprintf("Entry added to %s: %s", section, entry), nil
}
