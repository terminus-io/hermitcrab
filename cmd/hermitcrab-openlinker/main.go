package main

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	openlinker "github.com/OpenLinker-ai/openlinker-go"
	"github.com/terminus-io/hermitcrab/internal/app"
	"github.com/terminus-io/hermitcrab/internal/config"
	"github.com/terminus-io/hermitcrab/internal/openlinkerworker"
)

const sdkAgent = "hermitcrab/openlinker-native"

func main() {
	cfg := config.Load()
	slog.SetDefault(setupLogger(cfg.LogLevel))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	application, err := app.New(cfg)
	if err != nil {
		log.Fatalf("init app: %v", err)
	}
	defer application.Close()

	agent := openlinkerworker.New(application)
	slog.Info("hermitcrab openlinker worker starting", "model", cfg.LLMModel)
	if err := openlinker.WithAgent(agent).
		WithSDKAgent(sdkAgent).
		WithModel(cfg.LLMModel).
		Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatalf("openlinker worker failed: %v", err)
	}
	slog.Info("hermitcrab openlinker worker stopped")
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
