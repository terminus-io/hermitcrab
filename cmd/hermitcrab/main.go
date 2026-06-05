// hermitcrab — a lightweight, self-evolving AI agent.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/terminus-io/hermitcrab/internal/a2a"
	"github.com/terminus-io/hermitcrab/internal/agent"
	"github.com/terminus-io/hermitcrab/internal/config"
	"github.com/terminus-io/hermitcrab/internal/llm"
	"github.com/terminus-io/hermitcrab/internal/memory"
	"github.com/terminus-io/hermitcrab/internal/nudge"
	"github.com/terminus-io/hermitcrab/internal/registry"
	"github.com/terminus-io/hermitcrab/internal/resolve"
	"github.com/terminus-io/hermitcrab/internal/store"
	"github.com/terminus-io/hermitcrab/internal/skill"
	"github.com/terminus-io/hermitcrab/internal/tool"
)

func main() {
	cfg := config.Load()

	logger := setupLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	// Resolve the agent's public URL from the K8s environment.
	agentURL := resolve.AgentURL(cfg.Port)
	slog.Info("hermitcrab starting", "port", cfg.Port, "model", cfg.LLMModel, "url", agentURL)

	// -----------------------------------------------------------------------
	// 1. Memory
	// -----------------------------------------------------------------------
	memStore, err := memory.NewFileStore(cfg.MemoryDir)
	if err != nil {
		fatal("init memory store", err)
	}
	// Create default memory files on first boot.
	if err := memStore.InitDefaults(); err != nil {
		slog.Warn("init default memory files", "err", err)
	}
	// 1b. SQLite store for session persistence.
	dbPath := cfg.DataDir + "/store.db"
	dbStore, err := store.Open(dbPath)
	if err != nil {
		fatal("init sqlite store", err)
	}
	defer dbStore.Close()
	slog.Info("sqlite store opened", "path", dbPath)

	snapshotter := memory.NewSnapshotter(memStore)
	snapshot, err := snapshotter.Freeze()
	if err != nil {
		slog.Warn("freeze memory snapshot", "err", err)
	}
	slog.Info("memory loaded", "dir", cfg.MemoryDir, "memory_len", len(snapshot.Memory))

	// -----------------------------------------------------------------------
	// 2. Skills
	// -----------------------------------------------------------------------
	skillLdr := skill.NewLoader(cfg.SkillsDir)
	skillIdx, err := skillLdr.BuildIndex()
	if err != nil {
		slog.Warn("build skill index", "err", err)
	}
	slog.Info("skills loaded", "dir", cfg.SkillsDir, "count", skillIdx.Len())

	// -----------------------------------------------------------------------
	// 3. Tools (including self-evolving skill tools)
	// -----------------------------------------------------------------------
	reg := tool.NewRegistry()
	for _, t := range tool.FileOps(cfg.WorkDir) {
		must(reg.Register(t), "register file tool")
	}
	must(reg.Register(tool.ShellTool(cfg.AllowedCommandList(), 30*time.Second)), "register shell tool")
	must(reg.Register(tool.WebFetchTool()), "register web fetch tool")
	for _, t := range tool.SkillTools(skillLdr) {
		must(reg.Register(t), "register skill tool")
	}
	for _, t := range tool.MemoryTools(memStore) {
		must(reg.Register(t), "register memory tool")
	}
	// Self-evolving: agent can create/update skills from experience.
	must(reg.Register(tool.NewCreateSkillTool(skillLdr)), "register create_skill tool")
	must(reg.Register(tool.NewUpdateSkillTool(skillLdr)), "register update_skill tool")
	slog.Info("tools registered", "count", len(reg.List()))

	// -----------------------------------------------------------------------
	// 4. LLM
	// -----------------------------------------------------------------------
	if cfg.LLMAPIKey == "" {
		fatal("LLM_API_KEY", errors.New("LLM_API_KEY environment variable is required"))
	}
	llmClient := newLLMClient(cfg)
	slog.Info("llm client ready", "provider", cfg.LLMProvider, "base_url", cfg.LLMBaseURL)

	// -----------------------------------------------------------------------
	// 5. Agent
	// -----------------------------------------------------------------------
	promptBuilder := agent.NewPromptBuilder(snapshotter, skillLdr, reg)
	ag := agent.New(llmClient, reg, promptBuilder, cfg.LLMModel, cfg.LLMMaxTokens, cfg.MaxToolIterations)
	slog.Info("agent initialized", "max_iters", cfg.MaxToolIterations)

	// 5b. Nudge Engine — background review of conversations (Hermes-style).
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

	// -----------------------------------------------------------------------
	// 6. A2A Server
	// -----------------------------------------------------------------------
	registryURL := ""
	if cfg.RegistryEnabled {
		registryURL = cfg.RegistryURL
	}
	executor := a2a.NewAgentExecutor(ag, llmClient, skillLdr, memStore, dbStore, registryURL, agentURL, ne)
	srv := a2a.NewServer(agentURL, executor, skillLdr)

	addr := fmt.Sprintf("0.0.0.0:%d", cfg.Port)
	httpSrv := &http.Server{
		Addr:         addr,
		Handler:      srv.Handler(),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 600 * time.Second, // 10 min for long agent tasks
	}

	go func() {
		slog.Info("server listening", "addr", addr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fatal("server error", err)
		}
	}()

	// -----------------------------------------------------------------------
	// 7. Registry — optional self-registration (best-effort)
	// -----------------------------------------------------------------------
	if cfg.RegistryEnabled && cfg.RegistryURL != "" {
		go func() {
			time.Sleep(2 * time.Second) // wait for server to be ready
			registerWithRegistry(cfg, agentURL, skillLdr)
		}()
	}

	// -----------------------------------------------------------------------
	// Graceful shutdown
	// -----------------------------------------------------------------------
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	sig := <-quit
	slog.Info("shutting down", "signal", sig.String())

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		slog.Error("shutdown error", "err", err)
	}
	slog.Info("server stopped")
}

func registerWithRegistry(cfg *config.Config, agentURL string, skillLdr *skill.Loader) {
	skills := collectSkills(skillLdr)

	info := registry.AgentInfo{
		Name:            a2a.AgentName,
		Description:     a2a.AgentDescription,
		Version:         a2a.AgentVersion,
		URL:             agentURL,
		Skills:          skills,
		Tags:            []string{"ai", "llm", "agent"},
		Streaming:       true,
		ProtocolVersion: "1.0",
	}

	if err := registry.Register(context.Background(), cfg.RegistryURL, info); err != nil {
		slog.Warn("registry registration failed", "err", err)
	}
}

func collectSkills(skillLdr *skill.Loader) []registry.SkillInfo {
	var skills []registry.SkillInfo
	if idx := skillLdr.Index(); idx != nil {
		for _, s := range idx.Skills {
			skills = append(skills, registry.SkillInfo{
				ID:          s.Name,
				Name:        s.Name,
				Description: s.Description,
			})
		}
	}
	return skills
}

func setupLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl}))
}

func fatal(msg string, err error) {
	slog.Error(msg, "err", err)
	os.Exit(1)
}

func must(err error, msg string) {
	if err != nil {
		fatal(msg, err)
	}
}

func newLLMClient(cfg *config.Config) llm.Client {
	switch cfg.LLMProvider {
	case "openai":
		return llm.NewOpenAI(cfg.LLMBaseURL, cfg.LLMAPIKey)
	default:
		return llm.NewAnthropic(cfg.LLMBaseURL, cfg.LLMAPIKey)
	}
}
