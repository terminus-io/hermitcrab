package skill

import (
	"bufio"
	"fmt"
	"strings"
)

// ParseSkill parses a SKILL.md file's raw bytes into a Skill struct.
//
// Expected format (markdown headings):
//
//	# Skill Name
//	## Description
//	A one-line description.
//	## Triggers
//	- trigger one
//	- trigger two
//	## Steps
//	### Step 1: Do something
//	Action: the action to take
//	Expected: what should happen
//	### Step 2: Do something else
//	...
//	## Pitfalls
//	- pitfall one
//	- pitfall two
//
// Parsing is line-oriented; no YAML/Markdown library needed.
func ParseSkill(name string, content string) (*Skill, error) {
	s := &Skill{
		SkillSummary: SkillSummary{
			Name: name,
		},
	}

	scanner := bufio.NewScanner(strings.NewReader(content))
	var (
		currentSection string
		currentStep    *Step
		stepOrder      int
		descLines      []string
	)

	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)

		switch {
		case strings.HasPrefix(trimmed, "### Step"):
			// Finalize previous step.
			if currentStep != nil {
				s.Steps = append(s.Steps, *currentStep)
			}
			stepOrder++
			currentStep = &Step{Order: stepOrder}
			currentSection = "step"
			// Extract step description from heading.
			if desc := extractHeadingText(trimmed, "### Step"); desc != "" {
				currentStep.Description = desc
			}

		case strings.HasPrefix(trimmed, "## "):
			// Finalize previous step.
			if currentStep != nil {
				s.Steps = append(s.Steps, *currentStep)
				currentStep = nil
			}
			currentSection = strings.ToLower(strings.TrimPrefix(trimmed, "## "))
			currentSection = strings.TrimSpace(currentSection)

		case strings.HasPrefix(trimmed, "# "):
			if s.Name == "" || s.Name == name {
				s.Name = strings.TrimPrefix(trimmed, "# ")
				s.Name = strings.TrimSpace(s.Name)
			}
			currentSection = ""

		default:
			// Content lines — depends on current section.
			switch currentSection {
			case "description":
				if trimmed != "" {
					descLines = append(descLines, trimmed)
				}
			case "triggers":
				if strings.HasPrefix(trimmed, "- ") {
					s.Triggers = append(s.Triggers, strings.TrimPrefix(trimmed, "- "))
				}
			case "step":
				if currentStep != nil {
					if strings.HasPrefix(strings.ToLower(trimmed), "action:") {
						currentStep.Action = strings.TrimPrefix(trimmed, "Action:")
						currentStep.Action = strings.TrimSpace(currentStep.Action)
					} else if strings.HasPrefix(strings.ToLower(trimmed), "expected:") {
						currentStep.Expected = strings.TrimPrefix(trimmed, "Expected:")
						currentStep.Expected = strings.TrimSpace(currentStep.Expected)
					}
				}
			case "pitfalls":
				if strings.HasPrefix(trimmed, "- ") {
					s.Pitfalls = append(s.Pitfalls, strings.TrimPrefix(trimmed, "- "))
				}
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("skill: parse %s: %w", name, err)
	}

	// Finalize last step.
	if currentStep != nil {
		s.Steps = append(s.Steps, *currentStep)
	}

	// Build description from first non-empty line(s) after ## Description.
	s.Description = strings.Join(descLines, " ")
	if len(s.Description) > 200 {
		s.Description = s.Description[:200] + "..."
	}

	s.Content = content
	return s, nil
}

// extractHeadingText removes the heading prefix (e.g., "### Step 1:") and
// returns the remaining text.
func extractHeadingText(line, prefix string) string {
	// Find the prefix.
	idx := strings.Index(strings.ToLower(line), strings.ToLower(prefix))
	if idx < 0 {
		return ""
	}
	rest := line[idx+len(prefix):]
	// Remove leading colon, space, digits from "1: Do something" → "Do something"
	rest = strings.TrimSpace(rest)
	// Strip leading digit followed by colon or space.
	for len(rest) > 0 && (rest[0] >= '0' && rest[0] <= '9') {
		rest = rest[1:]
	}
	rest = strings.TrimLeft(rest, ":.- ")
	return rest
}
