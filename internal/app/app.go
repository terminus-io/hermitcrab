// Package app wires hermitcrab's runtime dependencies.
package app

import (
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/terminus-io/hermitcrab/internal/agent"
	"github.com/terminus-io/hermitcrab/internal/config"
	"github.com/terminus-io/hermitcrab/internal/llm"
	"github.com/terminus-io/hermitcrab/internal/memory"
	"github.com/terminus-io/hermitcrab/internal/nudge"
	"github.com/terminus-io/hermitcrab/internal/skill"
	"github.com/terminus-io/hermitcrab/internal/store"
	"github.com/terminus-io/hermitcrab/internal/tool"
)

// App owns the shared hermitcrab runtime objects used by all entrypoints.
type App struct {
	Config       *config.Config
	Agent        *agent.Agent
	LLMClient    llm.Client
	MemoryStore  *memory.FileStore
	Snapshotter  *memory.Snapshotter
	SkillLoader  *skill.Loader
	ToolRegistry *tool.Registry
	Store        *store.Store
	Nudge        *nudge.Engine
}

// New builds a hermitcrab runtime from configuration.
func New(cfg *config.Config) (*App, error) {
	if cfg == nil {
		cfg = config.Load()
	}

	memStore, err := memory.NewFileStore(cfg.MemoryDir)
	if err != nil {
		return nil, fmt.Errorf("init memory store: %w", err)
	}
	if err := memStore.InitDefaults(); err != nil {
		slog.Warn("init default memory files", "err", err)
	}

	dbPath := cfg.DataDir + "/store.db"
	dbStore, err := store.Open(dbPath)
	if err != nil {
		return nil, fmt.Errorf("init sqlite store: %w", err)
	}
	slog.Info("sqlite store opened", "path", dbPath)

	snapshotter := memory.NewSnapshotter(memStore)
	snapshot, err := snapshotter.Freeze()
	if err != nil {
		slog.Warn("freeze memory snapshot", "err", err)
	} else {
		slog.Info("memory loaded", "dir", cfg.MemoryDir, "memory_len", len(snapshot.Memory))
	}

	skillLdr := skill.NewLoader(cfg.SkillsDir)
	skillIdx, err := skillLdr.BuildIndex()
	if err != nil {
		slog.Warn("build skill index", "err", err)
	}
	if skillIdx != nil {
		slog.Info("skills loaded", "dir", cfg.SkillsDir, "count", skillIdx.Len())
	}

	reg := tool.NewRegistry()
	for _, t := range tool.FileOps(cfg.WorkDir) {
		if err := reg.Register(t); err != nil {
			_ = dbStore.Close()
			return nil, fmt.Errorf("register file tool: %w", err)
		}
	}
	if err := reg.Register(tool.ShellTool(cfg.AllowedCommandList(), 30*time.Second)); err != nil {
		_ = dbStore.Close()
		return nil, fmt.Errorf("register shell tool: %w", err)
	}
	if err := reg.Register(tool.WebFetchTool()); err != nil {
		_ = dbStore.Close()
		return nil, fmt.Errorf("register web fetch tool: %w", err)
	}
	for _, t := range tool.SkillTools(skillLdr) {
		if err := reg.Register(t); err != nil {
			_ = dbStore.Close()
			return nil, fmt.Errorf("register skill tool: %w", err)
		}
	}
	for _, t := range tool.MemoryTools(memStore, snapshotter) {
		if err := reg.Register(t); err != nil {
			_ = dbStore.Close()
			return nil, fmt.Errorf("register memory tool: %w", err)
		}
	}
	if err := reg.Register(tool.NewCreateSkillTool(skillLdr)); err != nil {
		_ = dbStore.Close()
		return nil, fmt.Errorf("register create_skill tool: %w", err)
	}
	if err := reg.Register(tool.NewUpdateSkillTool(skillLdr)); err != nil {
		_ = dbStore.Close()
		return nil, fmt.Errorf("register update_skill tool: %w", err)
	}
	slog.Info("tools registered", "count", len(reg.List()))

	if cfg.LLMAPIKey == "" {
		_ = dbStore.Close()
		return nil, errors.New("LLM_API_KEY environment variable is required")
	}
	llmClient := NewLLMClient(cfg)
	slog.Info("llm client ready", "provider", cfg.LLMProvider, "base_url", cfg.LLMBaseURL)

	promptBuilder := agent.NewPromptBuilder(snapshotter, skillLdr, reg)
	ag := agent.New(llmClient, reg, promptBuilder, cfg.LLMModel, cfg.LLMMaxTokens, cfg.MaxToolIterations)
	slog.Info("agent initialized", "max_iters", cfg.MaxToolIterations)

	var ne *nudge.Engine
	if cfg.NudgeMemoryInterval > 0 || cfg.NudgeSkillInterval > 0 {
		ne = nudge.New(ag, cfg.NudgeMemoryInterval, cfg.NudgeSkillInterval)
		slog.Info("nudge engine enabled",
			"memory_interval", cfg.NudgeMemoryInterval,
			"skill_interval", cfg.NudgeSkillInterval,
		)
	} else {
		slog.Info("nudge engine disabled (set NUDGE_MEMORY_INTERVAL / NUDGE_SKILL_INTERVAL > 0 to enable)")
	}

	return &App{
		Config:       cfg,
		Agent:        ag,
		LLMClient:    llmClient,
		MemoryStore:  memStore,
		Snapshotter:  snapshotter,
		SkillLoader:  skillLdr,
		ToolRegistry: reg,
		Store:        dbStore,
		Nudge:        ne,
	}, nil
}

// Close releases runtime resources.
func (a *App) Close() error {
	if a == nil || a.Store == nil {
		return nil
	}
	return a.Store.Close()
}

// NewLLMClient creates the configured LLM client.
func NewLLMClient(cfg *config.Config) llm.Client {
	switch cfg.LLMProvider {
	case "openai":
		return llm.NewOpenAI(cfg.LLMBaseURL, cfg.LLMAPIKey)
	default:
		return llm.NewAnthropic(cfg.LLMBaseURL, cfg.LLMAPIKey)
	}
}
