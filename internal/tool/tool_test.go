package tool_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/terminus-io/hermitcrab/internal/tool"
)

func TestFileOps(t *testing.T) {
	dir := t.TempDir()
	tools := tool.FileOps(dir)

	// Find the write tool.
	var writeTool, readTool tool.Tool
	for _, tl := range tools {
		switch tl.Name() {
		case "write_file":
			writeTool = tl
		case "read_file":
			readTool = tl
		}
	}
	if writeTool == nil || readTool == nil {
		t.Fatal("write_file or read_file not found")
	}

	// Write a file.
	result, err := writeTool.Execute(context.Background(), map[string]any{
		"path":    "test.txt",
		"content": "hello world",
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	t.Logf("write result: %s", result)

	// Read it back.
	result, err = readTool.Execute(context.Background(), map[string]any{
		"path": "test.txt",
	})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if result != "hello world" {
		t.Errorf("expected 'hello world', got %q", result)
	}

	// Verify on disk.
	data, err := os.ReadFile(filepath.Join(dir, "test.txt"))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != "hello world" {
		t.Errorf("on disk: %q", string(data))
	}
}

func TestFileEdit(t *testing.T) {
	dir := t.TempDir()
	tools := tool.FileOps(dir)

	var editTool tool.Tool
	for _, tl := range tools {
		if tl.Name() == "edit_file" {
			editTool = tl
			break
		}
	}
	if editTool == nil {
		t.Fatal("edit_file not found")
	}

	// Create a file first.
	os.WriteFile(filepath.Join(dir, "config.txt"), []byte("port: 8080\nhost: localhost\n"), 0o644)

	// Edit it.
	result, err := editTool.Execute(context.Background(), map[string]any{
		"path":       "config.txt",
		"old_string": "port: 8080",
		"new_string": "port: 9090",
	})
	if err != nil {
		t.Fatalf("Edit: %v", err)
	}
	t.Logf("edit result: %s", result)

	// Verify.
	data, err := os.ReadFile(filepath.Join(dir, "config.txt"))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != "port: 9090\nhost: localhost\n" {
		t.Errorf("on disk: %q", string(data))
	}
}

func TestShellTool_Allowlist(t *testing.T) {
	tl := tool.ShellTool([]string{"ls", "cat", "echo"}, 5)

	// Allowed command.
	result, err := tl.Execute(context.Background(), map[string]any{
		"command": "echo hello",
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	t.Logf("echo result: %s", result)

	// Blocked command.
	result, err = tl.Execute(context.Background(), map[string]any{
		"command": "curl http://example.com",
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result != "Command 'curl' is not in the allowed list. Allowed: ls, cat, echo" {
		t.Errorf("expected blocked message, got: %s", result)
	}
}

func TestShellTool_RuntimeEnv(t *testing.T) {
	tl := tool.ShellTool([]string{"sh"}, 5)
	ctx := tool.ContextWithRuntimeEnv(context.Background(), map[string]string{
		"OPENLINKER_RUN_ID": "run-test",
	})

	result, err := tl.Execute(ctx, map[string]any{
		"command":      `sh -c 'printf %s "$OPENLINKER_RUN_ID"'`,
		"timeout_secs": float64(5),
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result != "run-test" {
		t.Fatalf("result = %q, want run-test", result)
	}
}

func TestRegistry(t *testing.T) {
	reg := tool.NewRegistry()

	tools := tool.FileOps(t.TempDir())
	for _, tl := range tools {
		if err := reg.Register(tl); err != nil {
			t.Fatalf("Register: %v", err)
		}
	}

	// Check list.
	names := reg.Names()
	if len(names) != 3 {
		t.Errorf("expected 3 tool names, got %d: %v", len(names), names)
	}

	// Duplicate register should fail.
	err := reg.Register(tools[0])
	if err == nil {
		t.Error("expected error for duplicate registration")
	}

	// Get by name.
	tl := reg.Get("read_file")
	if tl == nil {
		t.Fatal("read_file not found")
	}

	// Get non-existent.
	tl = reg.Get("nonexistent")
	if tl != nil {
		t.Error("expected nil for nonexistent tool")
	}

	// ToolDefs.
	defs := reg.ToolDefs()
	if len(defs) != 3 {
		t.Errorf("expected 3 defs, got %d", len(defs))
	}
}
