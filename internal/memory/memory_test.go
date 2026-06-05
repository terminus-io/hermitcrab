package memory_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/terminus-io/hermitcrab/internal/memory"
)

func TestFileStore_ReadWrite(t *testing.T) {
	dir := t.TempDir()
	store, err := memory.NewFileStore(dir)
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}

	// Read non-existent file returns empty string.
	content, err := store.Read(memory.SectionMemory)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if content != "" {
		t.Errorf("expected empty content, got %q", content)
	}

	// Write content.
	n, err := store.Write(memory.SectionMemory, "test memory content")
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if n != 19 {
		t.Errorf("expected 19 bytes written, got %d", n)
	}

	// Read back.
	content, err = store.Read(memory.SectionMemory)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if content != "test memory content" {
		t.Errorf("expected 'test memory content', got %q", content)
	}

	// Verify file on disk.
	data, err := os.ReadFile(filepath.Join(dir, "MEMORY.md"))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != "test memory content" {
		t.Errorf("expected 'test memory content' on disk, got %q", string(data))
	}
}

func TestFileStore_CapacityLimit(t *testing.T) {
	dir := t.TempDir()
	store, err := memory.NewFileStore(dir)
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}

	// Write content exceeding the limit.
	bigContent := make([]byte, memory.MaxMemoryChars+1)
	for i := range bigContent {
		bigContent[i] = 'x'
	}
	_, err = store.Write(memory.SectionMemory, string(bigContent))
	if err == nil {
		t.Error("expected error for exceeding capacity limit")
	}
}

func TestFileStore_AppendEntry(t *testing.T) {
	dir := t.TempDir()
	store, err := memory.NewFileStore(dir)
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}

	// Append entries.
	if err := store.AppendEntry(memory.SectionMemory, "[convention] Use Go 1.25"); err != nil {
		t.Fatalf("AppendEntry 1: %v", err)
	}
	if err := store.AppendEntry(memory.SectionMemory, "[tool] kubectl is available"); err != nil {
		t.Fatalf("AppendEntry 2: %v", err)
	}

	// List entries.
	entries, err := store.ListEntries(memory.SectionMemory)
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	if entries[0].Content != "[convention] Use Go 1.25" {
		t.Errorf("entry 0: %q", entries[0].Content)
	}
	if entries[1].Content != "[tool] kubectl is available" {
		t.Errorf("entry 1: %q", entries[1].Content)
	}
}

func TestSnapshotter_Freeze(t *testing.T) {
	dir := t.TempDir()
	store, err := memory.NewFileStore(dir)
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}

	// Write to all three sections.
	store.Write(memory.SectionMemory, "memory content")
	store.Write(memory.SectionUser, "user content")
	store.Write(memory.SectionSoul, "soul content")

	// Freeze.
	snap := memory.NewSnapshotter(store)
	snapshot, err := snap.Freeze()
	if err != nil {
		t.Fatalf("Freeze: %v", err)
	}
	if snapshot.Memory != "memory content" {
		t.Errorf("Memory: %q", snapshot.Memory)
	}
	if snapshot.User != "user content" {
		t.Errorf("User: %q", snapshot.User)
	}
	if snapshot.Soul != "soul content" {
		t.Errorf("Soul: %q", snapshot.Soul)
	}
	if snapshot.FrozenAt.IsZero() {
		t.Error("FrozenAt is zero")
	}

	// Write new content — snapshot should NOT change.
	store.Write(memory.SectionMemory, "updated memory")
	snapshot2 := snap.Snapshot()
	if snapshot2.Memory != "memory content" {
		t.Error("snapshot should be frozen and not reflect new writes")
	}

	// Refresh.
	snapshot3, err := snap.Refresh()
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if snapshot3.Memory != "updated memory" {
		t.Error("after refresh, snapshot should reflect new writes")
	}
}
