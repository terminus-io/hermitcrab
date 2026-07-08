// Package resolve provides K8s-aware URL resolution for the agent.
//
// Inside a Kubernetes pod, the agent URL is resolved via three layers:
//  1. AGENT_URL env var — explicit full URL (highest priority)
//  2. AGENT_SERVICE_NAME env var — K8s Service name, builds Service DNS
//  3. Auto-detect — infers service name from pod hostname
//
// The default strategy is Service DNS (not pod DNS), because it works for
// both Deployment and StatefulSet workloads and remains stable across pod
// restarts. Use sessionAffinity: ClientIP on the Service to keep request
// chains sticky to the same pod.
//
// Outside K8s, falls back to http://localhost:<port>.
package resolve

import (
	"fmt"
	"os"
	"strings"
)

// AgentURL resolves the agent's public URL based on the runtime environment.
//
// Resolution order:
//  1. AGENT_URL — explicit override, used as-is
//  2. AGENT_SERVICE_NAME + K8s namespace → Service DNS:
//     http://<service>.<namespace>.svc.cluster.local:<port>
//  3. Auto-detect from pod hostname → infers service name, builds Service DNS
//  4. Fallback: http://localhost:<port>
func AgentURL(port int) string {
	// Layer 1: explicit URL override.
	if u := os.Getenv("AGENT_URL"); u != "" {
		return u
	}

	hostname, _ := os.Hostname()
	namespace := currentNamespace()

	if namespace != "" {
		// Layer 2: use AGENT_SERVICE_NAME if explicitly set.
		svcName := os.Getenv("AGENT_SERVICE_NAME")
		if svcName == "" {
			// Layer 3: infer service name from pod hostname.
			svcName = inferServiceName(hostname)
		}
		// Service DNS: <service>.<namespace>.svc.cluster.local:<port>
		return fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", svcName, namespace, port)
	}

	// Layer 4: outside K8s — fall back to localhost.
	return fmt.Sprintf("http://localhost:%d", port)
}

// currentNamespace reads the K8s namespace from the service account mount.
func currentNamespace() string {
	data, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// inferServiceName strips K8s pod suffixes to guess the owning resource name
// (Deployment or StatefulSet), which typically matches the Service name.
//
// Examples:
//   - hermitcrab-7d4f8ab6-x7k2q → hermitcrab  (Deployment pod)
//   - hermitcrab-0             → hermitcrab  (StatefulSet pod)
//   - my-app-v2-5f9c8-k3j2h   → my-app-v2   (Deployment with versioned name)
func inferServiceName(hostname string) string {
	if hostname == "" {
		return "agent"
	}

	parts := strings.Split(hostname, "-")
	if len(parts) <= 1 {
		return hostname
	}

	last := parts[len(parts)-1]

	// StatefulSet ordinal: trailing segment is purely numeric (e.g. "0", "1").
	if isNumeric(last) {
		return strings.Join(parts[:len(parts)-1], "-")
	}

	// Deployment pod: trailing two segments are ReplicaSet hash + Pod hash.
	// K8s hashes are 5+ alphanumeric chars (e.g. "7d4f8ab6", "x7k2q").
	if len(parts) >= 3 {
		secondLast := parts[len(parts)-2]
		if looksLikeHash(last) && looksLikeHash(secondLast) {
			return strings.Join(parts[:len(parts)-2], "-")
		}
	}

	// Single hash-like suffix — strip it.
	if looksLikeHash(last) {
		return strings.Join(parts[:len(parts)-1], "-")
	}

	return hostname
}

func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func looksLikeHash(s string) bool {
	if len(s) < 5 {
		return false
	}
	for _, c := range s {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}
