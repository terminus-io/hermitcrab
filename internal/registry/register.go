// Package registry handles optional self-registration with an a2a-registry instance.
//
// On startup, if REGISTRY_ENABLED=true and REGISTRY_URL is set, the agent calls
// POST /api/v1/agents to register itself. This is a non-blocking, best-effort
// operation — if registration fails, the agent logs a warning and continues.
package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// AgentInfo holds the agent's identity for registration.
type AgentInfo struct {
	Name            string
	Description     string
	Version         string
	URL             string
	Skills          []SkillInfo
	Tags            []string
	Streaming       bool
	ProtocolVersion string
}

// SkillInfo is a lightweight skill entry for the registry.
type SkillInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// RegisterPayload is the JSON body for POST /api/v1/agents.
type RegisterPayload struct {
	Name            string      `json:"name"`
	Description     string      `json:"description,omitempty"`
	Version         string      `json:"version,omitempty"`
	URL             string      `json:"url"`
	Skills          []SkillInfo `json:"skills,omitempty"`
	Tags            []string    `json:"tags,omitempty"`
	Streaming       bool        `json:"streaming,omitempty"`
	ProtocolVersion string      `json:"protocolVersion,omitempty"`
}

// Sync updates the registry with the current agent state.
//
// Since the registry API has no PUT/PATCH, we DELETE the old entry and
// re-POST. K8s finalizers can delay actual deletion, so we retry up to
// 5 times with a 1-second delay between attempts.
func Sync(ctx context.Context, registryURL string, info AgentInfo) error {
	if registryURL == "" {
		return fmt.Errorf("registry URL is empty")
	}

	// 1. Best-effort delete old entry.
	Deregister(ctx, registryURL, info.Name)

	// 2. Wait briefly for the K8s finalizer to process the deletion.
	time.Sleep(1 * time.Second)

	// 3. Retry registration up to 5 times.
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			time.Sleep(1 * time.Second)
		}

		err := Register(ctx, registryURL, info)
		if err == nil {
			return nil // success
		}

		// If the conflict is because the old entry still exists (409),
		// retry. Other errors are fatal.
		if strings.Contains(err.Error(), "409") || strings.Contains(err.Error(), "Conflict") {
			slog.Debug("registry sync: old entry still exists, retrying",
				"attempt", attempt+1,
				"err", err,
			)
			// Try deleting again.
			Deregister(ctx, registryURL, info.Name)
			lastErr = err
			continue
		}

		return err // non-retryable error
	}

	return fmt.Errorf("registry sync failed after 5 attempts: %w", lastErr)
}

// Deregister removes the agent from the registry. Safe to call even if not registered.
func Deregister(ctx context.Context, registryURL, name string) {
	if registryURL == "" {
		return
	}
	k8sName := sanitizeName(name)

	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodDelete,
		registryURL+"/api/v1/agents/"+k8sName, nil)
	if err != nil {
		slog.Warn("registry deregister: create request failed", "err", err)
		return
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		slog.Warn("registry deregister: request failed", "err", err)
		return
	}
	resp.Body.Close()

	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK {
		slog.Info("agent deregistered from registry", "name", name)
	}
}

// sanitizeName converts a display name to a K8s-safe resource name.
func sanitizeName(name string) string {
	name = strings.ToLower(name)
	name = strings.ReplaceAll(name, " ", "-")
	result := make([]byte, 0, len(name))
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '.' {
			result = append(result, c)
		}
	}
	if len(result) == 0 {
		return "agent"
	}
	return string(result)
}

// Register attempts to register the agent with an a2a-registry.
// Returns nil on success; on failure logs a warning and returns the error.
func Register(ctx context.Context, registryURL string, info AgentInfo) error {
	if registryURL == "" {
		return fmt.Errorf("registry URL is empty")
	}

	payload := RegisterPayload{
		Name:            info.Name,
		Description:     info.Description,
		Version:         info.Version,
		URL:             info.URL,
		Skills:          info.Skills,
		Tags:            info.Tags,
		Streaming:       info.Streaming,
		ProtocolVersion: info.ProtocolVersion,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal payload: %w", err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost,
		registryURL+"/api/v1/agents", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("register: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("registry returned status %d", resp.StatusCode)
	}

	slog.Info("agent registered with a2a-registry",
		"registry_url", registryURL,
		"agent_name", info.Name,
	)
	return nil
}
