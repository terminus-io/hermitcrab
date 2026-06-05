// Package resolve provides K8s-aware URL resolution for the agent.
//
// Inside a Kubernetes pod, the agent URL is derived from the pod hostname
// and namespace: http://<hostname>.<namespace>.svc.cluster.local:<port>
// Outside K8s, it falls back to http://localhost:<port>.
package resolve

import (
	"fmt"
	"os"
	"strings"
)

// AgentURL resolves the agent's public URL based on the runtime environment.
func AgentURL(port int) string {
	hostname, _ := os.Hostname()
	namespace := currentNamespace()

	// If we can determine both hostname (pod name) and namespace, build the
	// K8s service DNS name. Falls back to localhost otherwise.
	if hostname != "" && namespace != "" {
		// Pod hostname format: <deployment>-<hash>-<suffix>
		// We build a headless service URL: <pod>.<namespace>.svc.cluster.local
		return fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", hostname, namespace, port)
	}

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
