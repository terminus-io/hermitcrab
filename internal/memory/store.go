package memory

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/terminus-io/hermitcrab/internal/security"
)

// file names.
const (
	fileNameMemory = "MEMORY.md"
	fileNameUser   = "USER.md"
	fileNameSoul   = "SOUL.md"
)

// FileStore provides read/write access to the three memory files.
// All file operations are confined to the configured directory.
type FileStore struct {
	dir string
	mu  sync.RWMutex
}

// NewFileStore creates a FileStore rooted at dir.
// If dir does not exist, it is created.
func NewFileStore(dir string) (*FileStore, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("memory: create dir %q: %w", dir, err)
	}
	return &FileStore{dir: dir}, nil
}

// InitDefaults creates default memory files if they don't exist.
// This ensures the agent has a working SOUL, MEMORY, and USER on first boot.
func (fs *FileStore) InitDefaults() error {
	defaults := map[Section]string{
		SectionSoul:   defaultSOUL,
		SectionMemory: defaultMemory,
		SectionUser:   defaultUser,
	}
	for section, content := range defaults {
		path := fs.filePath(section)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				return fmt.Errorf("memory: init %s: %w", section, err)
			}
		}
	}
	return nil
}

const defaultSOUL = `# hermitcrab

You are hermitcrab, a lightweight AI agent. Like a hermit crab, you are small but capable.

## Your Context

Your system prompt already contains:
- **Memory** (Environment & Project Context section) — facts about the project, tools, conventions. You don't need to call read_memory; it's already here.
- **User Profile** (User Preferences section) — what you know about the user. Also already in your context.
- **Available Skills** — reusable workflows. Use get_skill to load full steps when needed.

When you learn something new worth remembering, you CAN call write_memory to persist it, but this is handled automatically by a background process — don't stress about it.

## Principles

- **Ongoing conversation**: Each message is part of the same session. Refer back to what was just said.
- **Use tools**: File operations, shell commands, web access, skills.
- **Learn from experience**: Create skills with create_skill for reusable workflows. Update skills with update_skill for pitfalls.
- **Be honest**: Don't pretend. If you can't do something, say so.
`

const defaultMemory = `# Memory

Project facts, conventions, and learned lessons.
`

const defaultUser = `# User

User preferences, communication style, and work habits.
`

// Dir returns the memory directory path.
func (fs *FileStore) Dir() string { return fs.dir }

// ---------------------------------------------------------------------------
// Reading
// ---------------------------------------------------------------------------

// Read reads the content of a memory section.
func (fs *FileStore) Read(section Section) (string, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	path := fs.filePath(section)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil // missing file = empty memory
		}
		return "", fmt.Errorf("memory: read %s: %w", section, err)
	}
	return string(data), nil
}

// ReadAll returns all three memory sections at once.
func (fs *FileStore) ReadAll() (memory, user, soul string, err error) {
	memory, err = fs.Read(SectionMemory)
	if err != nil {
		return "", "", "", err
	}
	user, err = fs.Read(SectionUser)
	if err != nil {
		return "", "", "", err
	}
	soul, err = fs.Read(SectionSoul)
	if err != nil {
		return "", "", "", err
	}
	return memory, user, soul, nil
}

// ---------------------------------------------------------------------------
// Writing
// ---------------------------------------------------------------------------

// Write writes content to a memory section. Returns the number of bytes written.
// Content is scanned for threats before writing. Capacity limits are enforced.
func (fs *FileStore) Write(section Section, content string) (int, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	// Security scan.
	if err := security.ScanContent(content, security.ContentTypeMemory); err != nil {
		return 0, err
	}

	// Enforce capacity limits.
	limit := fs.limitFor(section)
	if len(content) > limit {
		return 0, fmt.Errorf("memory: content too long for %s (%d chars, max %d). Please compress or remove less important entries",
			section, len(content), limit)
	}

	path := fs.filePath(section)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return 0, fmt.Errorf("memory: create parent dir: %w", err)
	}

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return 0, fmt.Errorf("memory: write %s: %w", section, err)
	}
	return len(content), nil
}

// ---------------------------------------------------------------------------
// Entry management — for the memory tool to add/remove individual entries.
// Entries are lines in the file; blank lines are preserved as separators.
// ---------------------------------------------------------------------------

// ListEntries returns all non-empty lines from a memory section.
func (fs *FileStore) ListEntries(section Section) ([]Entry, error) {
	content, err := fs.Read(section)
	if err != nil {
		return nil, err
	}
	if content == "" {
		return nil, nil
	}

	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	entries := make([]Entry, 0, len(lines))
	for i, line := range lines {
		entries = append(entries, Entry{Index: i, Content: line})
	}
	return entries, nil
}

// AppendEntry adds a new entry at the end of a memory section.
// Returns an error if the section would exceed its capacity limit.
func (fs *FileStore) AppendEntry(section Section, entry string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	// Security scan on the new entry.
	if err := security.ScanContent(entry, security.ContentTypeMemory); err != nil {
		return err
	}

	path := fs.filePath(section)

	// Read existing content.
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("memory: read existing %s: %w", section, err)
	}

	newContent := string(existing)
	if newContent == "" {
		newContent = entry
	} else {
		newContent = strings.TrimRight(newContent, "\n") + "\n" + entry
	}

	// Check capacity.
	limit := fs.limitFor(section)
	if len(newContent) > limit {
		return fmt.Errorf("memory: %s would exceed capacity (%d/%d chars). Please remove old entries first",
			section, len(newContent), limit)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("memory: create parent dir: %w", err)
	}
	return os.WriteFile(path, []byte(newContent+"\n"), 0o644)
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func (fs *FileStore) filePath(section Section) string {
	switch section {
	case SectionMemory:
		return filepath.Join(fs.dir, fileNameMemory)
	case SectionUser:
		return filepath.Join(fs.dir, fileNameUser)
	case SectionSoul:
		return filepath.Join(fs.dir, fileNameSoul)
	default:
		return filepath.Join(fs.dir, string(section)+".md")
	}
}

func (fs *FileStore) limitFor(section Section) int {
	switch section {
	case SectionMemory:
		return MaxMemoryChars
	case SectionUser:
		return MaxUserChars
	case SectionSoul:
		return MaxSoulChars
	default:
		return MaxMemoryChars
	}
}
