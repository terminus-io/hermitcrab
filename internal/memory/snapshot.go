package memory

import (
	"fmt"
	"sync"
	"time"
)

// Snapshotter manages frozen memory snapshots.
type Snapshotter struct {
	store    *FileStore
	mu       sync.RWMutex
	snapshot *Snapshot
}

// NewSnapshotter creates a Snapshotter backed by the given FileStore.
func NewSnapshotter(store *FileStore) *Snapshotter {
	return &Snapshotter{store: store}
}

// Freeze captures the current state of all memory files into an immutable snapshot.
// Enforces hard capacity limits — content beyond the limit is truncated.
func (s *Snapshotter) Freeze() (*Snapshot, error) {
	memory, user, soul, err := s.store.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("memory: freeze snapshot: %w", err)
	}

	snap := &Snapshot{
		Memory:   truncateTo(memory, MaxMemoryChars),
		User:     truncateTo(user, MaxUserChars),
		Soul:     truncateTo(soul, MaxSoulChars),
		FrozenAt: time.Now(),
	}
	s.mu.Lock()
	s.snapshot = snap
	s.mu.Unlock()
	return snap, nil
}

func truncateTo(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "\n... (truncated)"
}

// Snapshot returns the current frozen snapshot, or nil if not yet frozen.
func (s *Snapshotter) Snapshot() *Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snapshot
}

// Refresh re-freezes the snapshot from disk. Use sparingly — this invalidates
// the prefix cache. Typically only called on explicit user request or session reset.
func (s *Snapshotter) Refresh() (*Snapshot, error) {
	return s.Freeze()
}

// BuildPromptSections formats the snapshot into sections suitable for the
// system prompt. Returns empty strings for sections that are empty.
func (s *Snapshotter) BuildPromptSections(snap *Snapshot) PromptSections {
	if snap == nil {
		return PromptSections{}
	}
	return PromptSections{
		Soul:   snap.Soul,
		Memory: snap.Memory,
		User:   snap.User,
	}
}

// PromptSections holds the three memory-derived sections for system prompt assembly.
type PromptSections struct {
	Soul   string
	Memory string
	User   string
}
