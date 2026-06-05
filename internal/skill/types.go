// Package skill manages reusable operation manuals (skills) for the agent.
//
// Skills are stored as SKILL.md files in the skills directory. Each skill has:
//   - Name and description (loaded into the system prompt as a lightweight index)
//   - Triggers — keywords/phrases that signal the skill may be relevant
//   - Steps — the procedure to follow
//   - Pitfalls — lessons learned from past mistakes
//
// Loading is progressive: the index (name+description+triggers) is cheap and always
// available; full skill content is loaded on demand when a trigger matches.
package skill

import "time"

// ---------------------------------------------------------------------------
// Skill types
// ---------------------------------------------------------------------------

// SkillSummary is a lightweight entry in the skill index.
// It is included in the system prompt to help the LLM decide which skill to use.
type SkillSummary struct {
	Name        string   // skill name (from # heading)
	Description string   // one-line description (from ## Description)
	Triggers    []string // keywords that suggest this skill is relevant
	FilePath    string   // path to the SKILL.md file, relative to skills dir
}

// Skill is a fully-loaded skill with steps and pitfalls.
type Skill struct {
	SkillSummary
	Steps    []Step  // ordered procedure steps
	Pitfalls []string // lessons learned
	Content  string  // full markdown body (for the LLM)
}

// Step is one step in a skill procedure.
type Step struct {
	Order       int
	Description string
	Action      string // what to do
	Expected    string // expected outcome
}

// SkillIndex is a collection of skill summaries.
type SkillIndex struct {
	Skills    []SkillSummary
	UpdatedAt time.Time
}

// Len returns the number of skills in the index.
func (si *SkillIndex) Len() int {
	if si == nil {
		return 0
	}
	return len(si.Skills)
}

// Lookup finds a skill by name in the index. Returns nil if not found.
func (si *SkillIndex) Lookup(name string) *SkillSummary {
	if si == nil {
		return nil
	}
	for i := range si.Skills {
		if si.Skills[i].Name == name {
			return &si.Skills[i]
		}
	}
	return nil
}

// MatchTriggers returns skills whose triggers match the given text.
// Used by the agent to proactively decide which skill to load.
func (si *SkillIndex) MatchTriggers(text string) []SkillSummary {
	if si == nil {
		return nil
	}
	var matched []SkillSummary
	for _, s := range si.Skills {
		for _, t := range s.Triggers {
			if contains(text, t) {
				matched = append(matched, s)
				break
			}
		}
	}
	return matched
}

func contains(text, substr string) bool {
	return len(substr) > 0 && len(text) >= len(substr) && searchStr(text, substr)
}

func searchStr(text, substr string) bool {
	for i := 0; i <= len(text)-len(substr); i++ {
		if text[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
