// Package config loads configuration from environment variables.
// Only essential runtime settings are configurable — agent identity is hardcoded,
// the agent URL is auto-resolved from the K8s environment, and data directories
// default under /hermitcrab for a single PVC mount.
package config

import (
	"os"
	"strconv"
	"strings"
)

// Config holds runtime configuration.
type Config struct {
	// Server
	Port int // PORT, default 8080

	// LLM
	LLMProvider  string // LLM_PROVIDER: "anthropic" or "openai"
	LLMModel     string // LLM_MODEL
	LLMAPIKey    string // LLM_API_KEY (required, from Secret)
	LLMBaseURL   string // LLM_BASE_URL
	LLMMaxTokens int    // LLM_MAX_TOKENS

	// DataDir is the root for ALL persistent agent data (one PVC).
	// Derived paths: DataDir/memory, DataDir/skills, DataDir/work.
	DataDir string // DATA_DIR, default "/hermitcrab"

	// Derived (not configurable directly — computed from DataDir).
	MemoryDir string // DataDir/memory
	SkillsDir string // DataDir/skills
	WorkDir   string // DataDir/work (file operations sandbox)

	// Limits
	MaxToolIterations int // MAX_TOOL_ITERATIONS

	// Nudge Engine intervals (0 = disable)
	NudgeMemoryInterval int // NUDGE_MEMORY_INTERVAL
	NudgeSkillInterval  int // NUDGE_SKILL_INTERVAL

	// Security
	AllowedCommands string // ALLOWED_COMMANDS (comma-separated)

	// Registry — optional self-registration.
	RegistryEnabled bool   // REGISTRY_ENABLED
	RegistryURL     string // REGISTRY_URL

	// Logging
	LogLevel string // LOG_LEVEL
}

// Load reads configuration from environment variables.
func Load() *Config {
	c := &Config{
		Port: envInt("PORT", 8080),

		LLMProvider:  envStr("LLM_PROVIDER", "anthropic"),
		LLMModel:     envStr("LLM_MODEL", "claude-sonnet-4-20250514"),
		LLMAPIKey:    os.Getenv("LLM_API_KEY"),
		LLMBaseURL:   envStr("LLM_BASE_URL", "https://api.anthropic.com"),
		LLMMaxTokens: envInt("LLM_MAX_TOKENS", 4096),

		DataDir:             envStr("DATA_DIR", "/hermitcrab"),
		SkillsDir:           envStr("SKILLS_DIR", "/skills"),
		MaxToolIterations:   envInt("MAX_TOOL_ITERATIONS", 10),
		NudgeMemoryInterval: envInt("NUDGE_MEMORY_INTERVAL", 5),
		NudgeSkillInterval:  envInt("NUDGE_SKILL_INTERVAL", 5),
		AllowedCommands: envStr("ALLOWED_COMMANDS",
			"ls,cat,grep,find,git,echo,head,tail,wc,sort,uniq,cut,tr,awk,sed,curl,wget,ping"),
		RegistryEnabled: envBool("REGISTRY_ENABLED", false),
		RegistryURL:     envStr("REGISTRY_URL", ""),
		LogLevel:        envStr("LOG_LEVEL", "info"),
	}
	c.derivePaths()
	return c
}

func (c *Config) derivePaths() {
	if c.MemoryDir == "" {
		c.MemoryDir = c.DataDir + "/memory"
	}
	if c.SkillsDir == "" {
		c.SkillsDir = "/skills"
	}
	if c.WorkDir == "" {
		c.WorkDir = c.DataDir + "/work"
	}
}

// AllowedCommandList returns the allowed commands as a slice.
func (c *Config) AllowedCommandList() []string {
	if c.AllowedCommands == "" {
		return nil
	}
	parts := strings.Split(c.AllowedCommands, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

func envStr(key, defaultVal string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return defaultVal
}

func envInt(key string, defaultVal int) int {
	if v, ok := os.LookupEnv(key); ok {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return defaultVal
}

func envBool(key string, defaultVal bool) bool {
	if v, ok := os.LookupEnv(key); ok {
		switch strings.ToLower(v) {
		case "true", "1", "yes":
			return true
		case "false", "0", "no", "":
			return false
		}
	}
	return defaultVal
}
