package tool

import (
	"context"
	"fmt"
	"strings"

	"github.com/terminus-io/hermitcrab/internal/skill"
)

// ---------------------------------------------------------------------------
// Skills tools — expose skill operations to the agent
// ---------------------------------------------------------------------------

// SkillTools returns tools for skill management, backed by the skill Loader.
func SkillTools(loader *skill.Loader) []Tool {
	return []Tool{
		&listSkillsTool{loader: loader},
		&getSkillTool{loader: loader},
		&searchSkillsTool{loader: loader},
	}
}

// =========================================================================
// Self-evolving skill tools
// =========================================================================

// --- create_skill ---

type createSkillTool struct{ loader *skill.Loader }

// NewCreateSkillTool creates a tool that lets the agent turn its experience into a reusable skill.
func NewCreateSkillTool(loader *skill.Loader) Tool {
	return &createSkillTool{loader: loader}
}

func (t *createSkillTool) Name() string        { return "create_skill" }
func (t *createSkillTool) Description() string {
	return "Create a new reusable skill from a task you just completed. Use this when a task needed 3+ tool calls, you overcame errors, or you discovered a reusable workflow. The content should be formatted as a SKILL.md (markdown with # Name, ## Description, ## Triggers, ## Steps, ## Pitfalls)."
}
func (t *createSkillTool) Parameters() Parameters {
	return Parameters{
		Type: "object",
		Properties: map[string]Property{
			"name":    StrParam("A short, descriptive name for the skill (e.g. 'k8s-deploy')."),
			"content": StrParam("Full SKILL.md content in markdown format with sections: # Name, ## Description, ## Triggers, ## Steps, ## Pitfalls."),
		},
		Required: []string{"name", "content"},
	}
}

func (t *createSkillTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	name, _ := args["name"].(string)
	content, _ := args["content"].(string)
	if name == "" || content == "" {
		return "", fmt.Errorf("name and content are required")
	}

	if err := t.loader.Create(name, content); err != nil {
		return fmt.Sprintf("Failed to create skill: %v", err), nil
	}
	return fmt.Sprintf("Skill '%s' created successfully. It will be available in future sessions.", name), nil
}

// --- update_skill ---

type updateSkillTool struct{ loader *skill.Loader }

// NewUpdateSkillTool creates a tool that lets the agent add pitfalls and steps to an existing skill.
func NewUpdateSkillTool(loader *skill.Loader) Tool {
	return &updateSkillTool{loader: loader}
}

func (t *updateSkillTool) Name() string        { return "update_skill" }
func (t *updateSkillTool) Description() string {
	return "Update an existing skill with new pitfalls or steps learned during execution. Use this when you used a skill but encountered issues not covered by it, or found a better way to do something."
}
func (t *updateSkillTool) Parameters() Parameters {
	return Parameters{
		Type: "object",
		Properties: map[string]Property{
			"name":     StrParam("The name of the skill to update."),
			"pitfalls": StrParam("New pitfalls to add, one per line. Each describes a lesson learned. Leave empty if none."),
			"steps":    StrParam("New steps to append, one per line. Leave empty if none."),
		},
		Required: []string{"name"},
	}
}

func (t *updateSkillTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	name, _ := args["name"].(string)
	if name == "" {
		return "", fmt.Errorf("name is required")
	}

	var pitfalls, steps []string
	if p, ok := args["pitfalls"].(string); ok && p != "" {
		pitfalls = splitLines(p)
	}
	if s, ok := args["steps"].(string); ok && s != "" {
		steps = splitLines(s)
	}

	if len(pitfalls) == 0 && len(steps) == 0 {
		return "Nothing to update — no pitfalls or steps provided.", nil
	}

	if err := t.loader.Update(name, pitfalls, steps); err != nil {
		return fmt.Sprintf("Failed to update skill: %v", err), nil
	}
	return fmt.Sprintf("Skill '%s' updated successfully (%d pitfalls, %d steps added).", name, len(pitfalls), len(steps)), nil
}

func splitLines(s string) []string {
	var result []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			result = append(result, line)
		}
	}
	return result
}

// --- list_skills ---

type listSkillsTool struct{ loader *skill.Loader }

func (t *listSkillsTool) Name() string        { return "list_skills" }
func (t *listSkillsTool) Description() string { return "List all available skills with their names and descriptions." }
func (t *listSkillsTool) Parameters() Parameters {
	return Parameters{
		Type:       "object",
		Properties: map[string]Property{},
	}
}

func (t *listSkillsTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	skills := t.loader.List()
	if len(skills) == 0 {
		return "No skills available.", nil
	}

	var sb strings.Builder
	sb.WriteString("Available skills:\n")
	for _, s := range skills {
		sb.WriteString(fmt.Sprintf("- %s: %s\n", s.Name, s.Description))
	}
	return sb.String(), nil
}

// --- get_skill ---

type getSkillTool struct{ loader *skill.Loader }

func (t *getSkillTool) Name() string        { return "get_skill" }
func (t *getSkillTool) Description() string { return "Get the full content of a skill, including its steps and pitfalls." }
func (t *getSkillTool) Parameters() Parameters {
	return Parameters{
		Type: "object",
		Properties: map[string]Property{
			"name": StrParam("The name of the skill to retrieve."),
		},
		Required: []string{"name"},
	}
}

func (t *getSkillTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	name, _ := args["name"].(string)
	if name == "" {
		return "", fmt.Errorf("skill name is required")
	}

	s, err := t.loader.Load(name)
	if err != nil {
		return fmt.Sprintf("Skill not found: %v", err), nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("# %s\n\n", s.Name))
	sb.WriteString(fmt.Sprintf("## Description\n%s\n\n", s.Description))

	if len(s.Triggers) > 0 {
		sb.WriteString(fmt.Sprintf("## Triggers\n%s\n\n", strings.Join(s.Triggers, ", ")))
	}

	if len(s.Steps) > 0 {
		sb.WriteString("## Steps\n")
		for _, step := range s.Steps {
			sb.WriteString(fmt.Sprintf("- **Step %d**: %s\n", step.Order, step.Description))
			if step.Action != "" {
				sb.WriteString(fmt.Sprintf("  Action: %s\n", step.Action))
			}
			if step.Expected != "" {
				sb.WriteString(fmt.Sprintf("  Expected: %s\n", step.Expected))
			}
		}
		sb.WriteString("\n")
	}

	if len(s.Pitfalls) > 0 {
		sb.WriteString("## Pitfalls\n")
		for _, p := range s.Pitfalls {
			sb.WriteString(fmt.Sprintf("- %s\n", p))
		}
	}

	return sb.String(), nil
}

// --- search_skills ---

type searchSkillsTool struct{ loader *skill.Loader }

func (t *searchSkillsTool) Name() string        { return "search_skills" }
func (t *searchSkillsTool) Description() string { return "Search for skills by name or trigger keyword." }
func (t *searchSkillsTool) Parameters() Parameters {
	return Parameters{
		Type: "object",
		Properties: map[string]Property{
			"query": StrParam("Search query to match against skill names and trigger keywords."),
		},
		Required: []string{"query"},
	}
}

func (t *searchSkillsTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	query, _ := args["query"].(string)
	if query == "" {
		return "", fmt.Errorf("query is required")
	}

	results := t.loader.Search(query)
	if len(results) == 0 {
		return fmt.Sprintf("No skills found for query: %q", query), nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Skills matching %q:\n", query))
	for _, s := range results {
		sb.WriteString(fmt.Sprintf("- %s: %s\n", s.Name, s.Description))
	}
	return sb.String(), nil
}
