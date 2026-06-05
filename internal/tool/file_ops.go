package tool

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ---------------------------------------------------------------------------
// file_read — read a file
// ---------------------------------------------------------------------------

type fileReadTool struct{ allowedRoot string }

func (t *fileReadTool) Name() string        { return "read_file" }
func (t *fileReadTool) Description() string { return "Read the contents of a file." }
func (t *fileReadTool) Parameters() Parameters {
	return Parameters{
		Type: "object",
		Properties: map[string]Property{
			"path": StrParam("Path to the file to read (relative or absolute within allowed directories)."),
		},
		Required: []string{"path"},
	}
}

func (t *fileReadTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	path, _ := args["path"].(string)
	if path == "" {
		return "", fmt.Errorf("path is required")
	}

	fullPath := t.resolve(path)
	data, err := os.ReadFile(fullPath)
	if err != nil {
		return fmt.Sprintf("Error reading file: %v", err), nil
	}
	return string(data), nil
}

func (t *fileReadTool) resolve(p string) string {
	if filepath.IsAbs(p) {
		return filepath.Join(t.allowedRoot, p)
	}
	return filepath.Join(t.allowedRoot, p)
}

// ---------------------------------------------------------------------------
// file_write — write a file
// ---------------------------------------------------------------------------

type fileWriteTool struct{ allowedRoot string }

func (t *fileWriteTool) Name() string        { return "write_file" }
func (t *fileWriteTool) Description() string { return "Write content to a file. Creates the file if it does not exist." }
func (t *fileWriteTool) Parameters() Parameters {
	return Parameters{
		Type: "object",
		Properties: map[string]Property{
			"path":    StrParam("Path to the file to write."),
			"content": StrParam("Content to write to the file."),
		},
		Required: []string{"path", "content"},
	}
}

func (t *fileWriteTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	path, _ := args["path"].(string)
	content, _ := args["content"].(string)

	fullPath := filepath.Join(t.allowedRoot, path)
	dir := filepath.Dir(fullPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Sprintf("Error creating directory: %v", err), nil
	}

	if err := os.WriteFile(fullPath, []byte(content), 0o644); err != nil {
		return fmt.Sprintf("Error writing file: %v", err), nil
	}
	return fmt.Sprintf("File written: %s (%d bytes)", path, len(content)), nil
}

// ---------------------------------------------------------------------------
// file_edit — find-and-replace in a file
// ---------------------------------------------------------------------------

type fileEditTool struct{ allowedRoot string }

func (t *fileEditTool) Name() string        { return "edit_file" }
func (t *fileEditTool) Description() string { return "Perform exact string replacement in a file. The old_string must match exactly once." }
func (t *fileEditTool) Parameters() Parameters {
	return Parameters{
		Type: "object",
		Properties: map[string]Property{
			"path":      StrParam("Path to the file to edit."),
			"old_string": StrParam("The text to replace (must match exactly)."),
			"new_string": StrParam("The text to replace with."),
		},
		Required: []string{"path", "old_string", "new_string"},
	}
}

func (t *fileEditTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	path, _ := args["path"].(string)
	oldStr, _ := args["old_string"].(string)
	newStr, _ := args["new_string"].(string)

	fullPath := filepath.Join(t.allowedRoot, path)
	data, err := os.ReadFile(fullPath)
	if err != nil {
		return fmt.Sprintf("Error reading file: %v", err), nil
	}

	content := string(data)
	count := strings.Count(content, oldStr)
	if count == 0 {
		return "Error: old_string not found in file.", nil
	}
	if count > 1 {
		return fmt.Sprintf("Error: old_string matches %d times — must match exactly once. Provide more context.", count), nil
	}

	newContent := strings.Replace(content, oldStr, newStr, 1)
	if err := os.WriteFile(fullPath, []byte(newContent), 0o644); err != nil {
		return fmt.Sprintf("Error writing file: %v", err), nil
	}
	return fmt.Sprintf("File edited: %s (1 replacement)", path), nil
}

// ---------------------------------------------------------------------------
// FileOps creates all file operation tools confined to the given root directory.
// ---------------------------------------------------------------------------

// FileOps returns file read, write, and edit tools scoped to rootDir.
func FileOps(rootDir string) []Tool {
	return []Tool{
		&fileReadTool{allowedRoot: rootDir},
		&fileWriteTool{allowedRoot: rootDir},
		&fileEditTool{allowedRoot: rootDir},
	}
}
