package skill

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Loader manages the skills directory, provides progressive loading:
//   1. BuildIndex() — scan directory, parse only name+description+triggers (cheap)
//   2. Load(name) — parse full SKILL.md when the agent needs a specific skill
//   3. Create(name, content) — write a new SKILL.md from agent experience
//   4. Update(name, content) — patch an existing SKILL.md
type Loader struct {
	dir   string
	index *SkillIndex
	cache map[string]*Skill // full skills loaded on demand
	dirty bool              // set when skills are created or updated
	mu    sync.RWMutex
}

// NewLoader creates a Loader for the given skills directory.
func NewLoader(dir string) *Loader {
	return &Loader{
		dir:   dir,
		cache: make(map[string]*Skill),
	}
}

// Dir returns the skills directory.
func (l *Loader) Dir() string { return l.dir }

// ---------------------------------------------------------------------------
// Indexing
// ---------------------------------------------------------------------------

// BuildIndex scans the skills directory and builds a lightweight index.
// Only name, description, and triggers are parsed from each SKILL.md.
func (l *Loader) BuildIndex() (*SkillIndex, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	index := &SkillIndex{
		UpdatedAt: time.Now(),
	}

	entries, err := os.ReadDir(l.dir)
	if err != nil {
		if os.IsNotExist(err) {
			l.index = index
			return index, nil
		}
		return nil, fmt.Errorf("skill: read dir %q: %w", l.dir, err)
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		skillFile := filepath.Join(l.dir, entry.Name(), "SKILL.md")
		data, err := os.ReadFile(skillFile)
		if err != nil {
			if os.IsNotExist(err) {
				continue // skip directories without SKILL.md
			}
			return nil, fmt.Errorf("skill: read %s: %w", skillFile, err)
		}

		summary, err := parseSummary(entry.Name(), string(data))
		if err != nil {
			return nil, fmt.Errorf("skill: parse summary %s: %w", entry.Name(), err)
		}
		summary.FilePath = filepath.Join(entry.Name(), "SKILL.md")
		index.Skills = append(index.Skills, *summary)
	}

	l.index = index
	return index, nil
}

// Index returns the current skill index, or nil if not yet built.
func (l *Loader) Index() *SkillIndex {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.index
}

// ---------------------------------------------------------------------------
// Full loading
// ---------------------------------------------------------------------------

// Load fully parses and caches a single skill by name.
func (l *Loader) Load(name string) (*Skill, error) {
	// Check cache first.
	l.mu.RLock()
	if s, ok := l.cache[name]; ok {
		l.mu.RUnlock()
		return s, nil
	}
	l.mu.RUnlock()

	// Find the file path from the index.
	idx := l.Index()
	if idx == nil {
		return nil, fmt.Errorf("skill: index not built")
	}
	summary := idx.Lookup(name)
	if summary == nil {
		return nil, fmt.Errorf("skill: %q not found in index", name)
	}

	// Parse full skill.
	fullPath := filepath.Join(l.dir, summary.FilePath)
	data, err := os.ReadFile(fullPath)
	if err != nil {
		return nil, fmt.Errorf("skill: read %s: %w", fullPath, err)
	}

	skill, err := ParseSkill(name, string(data))
	if err != nil {
		return nil, err
	}
	skill.FilePath = summary.FilePath

	// Cache it.
	l.mu.Lock()
	l.cache[name] = skill
	l.mu.Unlock()

	return skill, nil
}

// Search finds skills whose name or triggers match the given query.
func (l *Loader) Search(query string) []SkillSummary {
	idx := l.Index()
	if idx == nil {
		return nil
	}
	query = strings.ToLower(query)

	var results []SkillSummary
	for _, s := range idx.Skills {
		if contains(strings.ToLower(s.Name), query) {
			results = append(results, s)
			continue
		}
		for _, t := range s.Triggers {
			if contains(strings.ToLower(t), query) {
				results = append(results, s)
				break
			}
		}
	}
	return results
}

// ---------------------------------------------------------------------------
// Self-evolving: create and update skills from agent experience.
// ---------------------------------------------------------------------------

// Create writes a new SKILL.md from the given name and markdown content.
// The skill directory is derived from the name (lowercased, spaces → dashes).
// After creation, the index is rebuilt.
func (l *Loader) Create(name, content string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	dirName := sanitizeDirName(name)
	skillDir := filepath.Join(l.dir, dirName)
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		return fmt.Errorf("skill: create dir %s: %w", skillDir, err)
	}

	skillFile := filepath.Join(skillDir, "SKILL.md")
	if err := os.WriteFile(skillFile, []byte(content), 0o644); err != nil {
		return fmt.Errorf("skill: write %s: %w", skillFile, err)
	}

	// Invalidate cache and mark dirty.
	l.cache = make(map[string]*Skill)
	l.dirty = true

	// Rebuild index to include the new skill.
	return l.rebuildLocked()
}

// Update patches an existing SKILL.md by appending new pitfalls and/or steps.
// The skill must already exist.
func (l *Loader) Update(name string, pitfalls, steps []string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	idx := l.index
	if idx == nil {
		return fmt.Errorf("skill: index not built")
	}
	summary := idx.Lookup(name)
	if summary == nil {
		return fmt.Errorf("skill: %q not found", name)
	}

	fullPath := filepath.Join(l.dir, summary.FilePath)
	existing, err := os.ReadFile(fullPath)
	if err != nil {
		return fmt.Errorf("skill: read %s: %w", fullPath, err)
	}

	content := string(existing)

	// Append pitfalls.
	if len(pitfalls) > 0 {
		if !strings.Contains(content, "## Pitfalls") {
			content = strings.TrimRight(content, "\n") + "\n\n## Pitfalls\n"
		}
		for _, p := range pitfalls {
			content = strings.TrimRight(content, "\n") + "\n- " + p
		}
		content += "\n"
	}

	// Append steps.
	if len(steps) > 0 {
		if !strings.Contains(content, "## Steps") {
			content = strings.TrimRight(content, "\n") + "\n\n## Steps\n"
		}
		for _, s := range steps {
			content = strings.TrimRight(content, "\n") + "\n### Step: " + s
		}
		content += "\n"
	}

	if err := os.WriteFile(fullPath, []byte(content+"\n"), 0o644); err != nil {
		return fmt.Errorf("skill: write %s: %w", fullPath, err)
	}

	// Invalidate cache entry and mark dirty.
	delete(l.cache, name)
	l.dirty = true
	return nil
}

// IsDirty reports whether skills have been created or updated since the last ClearDirty.
func (l *Loader) IsDirty() bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.dirty
}

// ClearDirty resets the dirty flag after syncing with the registry.
func (l *Loader) ClearDirty() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.dirty = false
}

func (l *Loader) rebuildLocked() error {
	index := &SkillIndex{UpdatedAt: time.Now()}

	entries, err := os.ReadDir(l.dir)
	if err != nil {
		if os.IsNotExist(err) {
			l.index = index
			return nil
		}
		return err
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		skillFile := filepath.Join(l.dir, entry.Name(), "SKILL.md")
		data, err := os.ReadFile(skillFile)
		if err != nil {
			continue
		}
		summary, err := parseSummary(entry.Name(), string(data))
		if err != nil {
			continue
		}
		summary.FilePath = filepath.Join(entry.Name(), "SKILL.md")
		index.Skills = append(index.Skills, *summary)
	}

	l.index = index
	return nil
}

func sanitizeDirName(name string) string {
	name = strings.ToLower(name)
	name = strings.ReplaceAll(name, " ", "-")
	result := make([]byte, 0, len(name))
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			result = append(result, c)
		}
	}
	if len(result) == 0 {
		return "unnamed-skill"
	}
	return string(result)
}

// List returns all skill summaries.
func (l *Loader) List() []SkillSummary {
	idx := l.Index()
	if idx == nil {
		return nil
	}
	return idx.Skills
}

// ---------------------------------------------------------------------------
// Summary parsing (lightweight — only name, description, triggers)
// ---------------------------------------------------------------------------

func parseSummary(name string, content string) (*SkillSummary, error) {
	s := &SkillSummary{Name: name}
	scanner := bufioScanner(content)
	var (
		currentSection string
		descLines      []string
	)

	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)

		switch {
		case strings.HasPrefix(trimmed, "# "):
			if s.Name == "" || s.Name == name {
				s.Name = strings.TrimPrefix(trimmed, "# ")
			}
		case strings.HasPrefix(trimmed, "## "):
			currentSection = strings.ToLower(strings.TrimPrefix(trimmed, "## "))
			currentSection = strings.TrimSpace(currentSection)
		default:
			switch currentSection {
			case "description":
				if trimmed != "" {
					descLines = append(descLines, trimmed)
				}
			case "triggers":
				if strings.HasPrefix(trimmed, "- ") {
					s.Triggers = append(s.Triggers, strings.TrimPrefix(trimmed, "- "))
				}
			}
		}
	}

	s.Description = strings.Join(descLines, " ")
	if len(s.Description) > 200 {
		s.Description = s.Description[:200] + "..."
	}
	return s, nil
}

func bufioScanner(content string) *scannerAdapter {
	return &scannerAdapter{lines: strings.Split(content, "\n"), idx: -1}
}

type scannerAdapter struct {
	lines []string
	idx   int
	err   error
}

func (s *scannerAdapter) Scan() bool {
	s.idx++
	return s.idx < len(s.lines)
}

func (s *scannerAdapter) Text() string {
	if s.idx < len(s.lines) {
		return s.lines[s.idx]
	}
	return ""
}

func (s *scannerAdapter) Err() error { return s.err }
