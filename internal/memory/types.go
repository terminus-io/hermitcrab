// Package memory manages the agent's persistent memory system.
//
// Three files constitute the agent's knowledge:
//   - SOUL.md: agent identity, personality, core principles (max ~1000 chars)
//   - MEMORY.md: project facts, conventions, learned lessons (max ~2200 chars)
//   - USER.md: user preferences, communication style (max ~1375 chars)
//
// At session start, a frozen snapshot is captured and used throughout the session
// to protect the LLM prefix cache. Writes go to disk but don't affect the snapshot.
package memory

import "time"

// ---------------------------------------------------------------------------
// Capacity limits — force compression and prioritization.
// ---------------------------------------------------------------------------

const (
	MaxMemoryChars = 2200
	MaxUserChars   = 1375
	MaxSoulChars   = 1000
)

// ---------------------------------------------------------------------------
// Memory section identifiers.
// ---------------------------------------------------------------------------

// Section represents which memory file to read or write.
type Section string

const (
	SectionMemory Section = "memory"
	SectionUser   Section = "user"
	SectionSoul   Section = "soul"
)

// ---------------------------------------------------------------------------
// Snapshot — frozen at session start.
// ---------------------------------------------------------------------------

// Snapshot holds an immutable copy of the three memory files captured at
// session start. It is passed to the system-prompt builder and never modified
// during a session — this protects the LLM prefix cache.
type Snapshot struct {
	Memory   string    // MEMORY.md content
	User     string    // USER.md content
	Soul     string    // SOUL.md content
	FrozenAt time.Time // when the snapshot was taken
}

// IsZero reports whether the snapshot is empty (no files loaded).
func (s *Snapshot) IsZero() bool {
	return s == nil || s.FrozenAt.IsZero()
}

// ---------------------------------------------------------------------------
// Memory entry — used when listing entries for the tool.
// ---------------------------------------------------------------------------

// Entry represents one item in a memory file.
// Entries are delimited by newlines; the agent sees and manages them individually.
type Entry struct {
	Index   int    // position in the file
	Content string // the entry text
}
