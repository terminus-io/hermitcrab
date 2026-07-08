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
	"github.com/terminus-io/hermitcrab/internal/app"
	"github.com/terminus-io/hermitcrab/internal/config"
	"github.com/terminus-io/hermitcrab/internal/registry"
	"github.com/terminus-io/hermitcrab/internal/resolve"
	"github.com/terminus-io/hermitcrab/internal/skill"
)

func main() {
	cfg := config.Load()

	logger := setupLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	// Resolve the agent's public URL from the K8s environment.
	agentURL := resolve.AgentURL(cfg.Port)
	slog.Info("hermitcrab starting", "port", cfg.Port, "model", cfg.LLMModel, "url", agentURL)

	application, err := app.New(cfg)
	if err != nil {
		fatal("init app", err)
	}
	defer application.Close()

	// -----------------------------------------------------------------------
	// A2A Server
	// -----------------------------------------------------------------------
	registryURL := ""
	if cfg.RegistryEnabled {
		registryURL = cfg.RegistryURL
	}
	executor := a2a.NewAgentExecutor(
		application.Agent,
		application.LLMClient,
		application.SkillLoader,
		application.MemoryStore,
		application.Store,
		registryURL,
		agentURL,
		application.Nudge,
		application.Snapshotter,
	)
	srv := a2a.NewServer(agentURL, executor, application.SkillLoader)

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
			registerWithRegistry(cfg, agentURL, application.SkillLoader)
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
