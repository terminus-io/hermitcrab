// Package tool defines the Tool interface and provides a thread-safe registry
// plus the built-in tool implementations.
package tool

import (
	"context"
	"fmt"
	"sync"
)

// ---------------------------------------------------------------------------
// Tool interface
// ---------------------------------------------------------------------------

// Tool is a single callable tool available to the agent.
type Tool interface {
	// Name returns the tool name, used as the function name in LLM tool calls.
	Name() string
	// Description explains what the tool does. Included in the system prompt.
	Description() string
	// Parameters returns the JSON Schema for the tool's arguments.
	Parameters() Parameters
	// Execute runs the tool with the given arguments. Returns the result as a string
	// that is sent back to the LLM as a tool result message.
	Execute(ctx context.Context, args map[string]any) (string, error)
}

// Parameters describes the JSON Schema for a tool's arguments.
type Parameters struct {
	Type       string              `json:"type"`
	Properties map[string]Property `json:"properties"`
	Required   []string            `json:"required,omitempty"`
}

// Property describes one parameter.
type Property struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Enum        []string `json:"enum,omitempty"`
}

// ---------------------------------------------------------------------------
// Registry
// ---------------------------------------------------------------------------

// Registry is a thread-safe collection of tools.
type Registry struct {
	tools map[string]Tool
	mu    sync.RWMutex
}

// NewRegistry creates an empty tool registry.
func NewRegistry() *Registry {
	return &Registry{tools: make(map[string]Tool)}
}

// Register adds a tool to the registry. Returns an error if the name is already taken.
func (r *Registry) Register(t Tool) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	name := t.Name()
	if _, exists := r.tools[name]; exists {
		return fmt.Errorf("tool: %q already registered", name)
	}
	r.tools[name] = t
	return nil
}

// Get looks up a tool by name. Returns nil if not found.
func (r *Registry) Get(name string) Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.tools[name]
}

// List returns all registered tools in no particular order.
func (r *Registry) List() []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]Tool, 0, len(r.tools))
	for _, t := range r.tools {
		result = append(result, t)
	}
	return result
}

// ToolDefs returns tool definitions formatted for the LLM API.
func (r *Registry) ToolDefs() []ToolDef {
	r.mu.RLock()
	defer r.mu.RUnlock()
	defs := make([]ToolDef, 0, len(r.tools))
	for _, t := range r.tools {
		defs = append(defs, ToolDef{
			Name:        t.Name(),
			Description: t.Description(),
			Parameters:  t.Parameters(),
		})
	}
	return defs
}

// ToolDef is the LLM-facing tool definition.
type ToolDef struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Parameters  Parameters `json:"parameters"`
}

// Names returns all registered tool names.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.tools))
	for n := range r.tools {
		names = append(names, n)
	}
	return names
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// StrParam is shorthand for creating a string Property.
func StrParam(desc string) Property {
	return Property{Type: "string", Description: desc}
}

// IntParam is shorthand for creating an integer Property.
func IntParam(desc string) Property {
	return Property{Type: "integer", Description: desc}
}

// BoolParam is shorthand for creating a boolean Property.
func BoolParam(desc string) Property {
	return Property{Type: "boolean", Description: desc}
}
