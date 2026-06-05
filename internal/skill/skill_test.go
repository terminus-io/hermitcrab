package skill_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/terminus-io/hermitcrab/internal/skill"
)

func TestParseSkill(t *testing.T) {
	content := `# K8s Deploy

## Description
Deploy an application to a Kubernetes cluster.

## Triggers
- deploy
- kubernetes
- k8s

## Steps

### Step 1: Build image
Action: docker build -t app:latest .
Expected: Image builds successfully

### Step 2: Push image
Action: docker push app:latest
Expected: Image pushed

## Pitfalls
- Always set securityContext
- Check registry access
`
	s, err := skill.ParseSkill("k8s-deploy", content)
	if err != nil {
		t.Fatalf("ParseSkill: %v", err)
	}

	if s.Name != "K8s Deploy" {
		t.Errorf("name = %q", s.Name)
	}
	if s.Description != "Deploy an application to a Kubernetes cluster." {
		t.Errorf("description = %q", s.Description)
	}
	if len(s.Triggers) != 3 {
		t.Fatalf("expected 3 triggers, got %d", len(s.Triggers))
	}
	if len(s.Steps) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(s.Steps))
	}
	if s.Steps[0].Action != "docker build -t app:latest ." {
		t.Errorf("step 1 action = %q", s.Steps[0].Action)
	}
	if len(s.Pitfalls) != 2 {
		t.Fatalf("expected 2 pitfalls, got %d", len(s.Pitfalls))
	}
}

func TestLoader_BuildIndex(t *testing.T) {
	// Create a temp skills directory with one skill.
	dir := t.TempDir()
	skillDir := filepath.Join(dir, "k8s-deploy")
	os.MkdirAll(skillDir, 0o755)
	os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(`# K8s Deploy
## Description
Deploy to Kubernetes.
## Triggers
- deploy
- k8s
`), 0o644)

	loader := skill.NewLoader(dir)
	idx, err := loader.BuildIndex()
	if err != nil {
		t.Fatalf("BuildIndex: %v", err)
	}
	if idx.Len() != 1 {
		t.Fatalf("expected 1 skill, got %d", idx.Len())
	}

	summary := idx.Lookup("K8s Deploy")
	if summary == nil {
		t.Fatal("lookup returned nil")
	}
	if summary.Description != "Deploy to Kubernetes." {
		t.Errorf("description = %q", summary.Description)
	}

	// Progrssive load.
	full, err := loader.Load("K8s Deploy")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if full.Name != "K8s Deploy" {
		t.Errorf("name = %q", full.Name)
	}
}

func TestLoader_Search(t *testing.T) {
	dir := t.TempDir()
	skillDir := filepath.Join(dir, "k8s-deploy")
	os.MkdirAll(skillDir, 0o755)
	os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(`# K8s Deploy
## Description
Deploy to Kubernetes.
## Triggers
- deploy
- k8s
- kubernetes
`), 0o644)

	loader := skill.NewLoader(dir)
	loader.BuildIndex()

	// Search by trigger keyword.
	results := loader.Search("deploy")
	if len(results) != 1 {
		t.Fatalf("expected 1 result for 'deploy', got %d", len(results))
	}

	// Search by name.
	results = loader.Search("k8s")
	if len(results) != 1 {
		t.Fatalf("expected 1 result for 'k8s', got %d", len(results))
	}

	// No match.
	results = loader.Search("nonexistent")
	if len(results) != 0 {
		t.Fatalf("expected 0 results, got %d", len(results))
	}
}

func TestSkillIndex_MatchTriggers(t *testing.T) {
	idx := &skill.SkillIndex{
		Skills: []skill.SkillSummary{
			{Name: "k8s", Triggers: []string{"deploy", "kubernetes"}},
			{Name: "git", Triggers: []string{"commit", "push", "branch"}},
			{Name: "test", Triggers: []string{"test", "coverage"}},
		},
	}

	matched := idx.MatchTriggers("please deploy this app to production")
	if len(matched) != 1 || matched[0].Name != "k8s" {
		t.Errorf("expected k8s match, got %v", matched)
	}

	matched = idx.MatchTriggers("run the tests and check coverage")
	if len(matched) != 1 || matched[0].Name != "test" {
		t.Errorf("expected test match, got %v", matched)
	}

	matched = idx.MatchTriggers("what's the weather like?")
	if len(matched) != 0 {
		t.Errorf("expected no matches, got %v", matched)
	}
}
