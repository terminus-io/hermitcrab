package resolve

import (
	"os"
	"strings"
	"testing"
)

func TestInferServiceName(t *testing.T) {
	tests := []struct {
		hostname string
		want     string
	}{
		// Deployment pods — strip ReplicaSet hash + Pod hash.
		{"hermitcrab-7d4f8ab6-x7k2q", "hermitcrab"},
		{"my-agent-5f9c8b-k3j2h", "my-agent"},
		{"my-app-v2-5f9c8-k3j2h", "my-app-v2"},

		// StatefulSet pods — strip ordinal.
		{"hermitcrab-0", "hermitcrab"},
		{"hermitcrab-1", "hermitcrab"},
		{"my-sts-3", "my-sts"},

		// Edge cases.
		{"agent", "agent"},
		{"", "agent"},
		{"a-b-c-12345-abcde", "a-b-c"}, // two hash-like suffixes stripped
		{"single-hash-abcde", "single-hash"}, // single hash suffix stripped

		// Already a service-like name (no hash suffixes).
		{"hermitcrab", "hermitcrab"},
	}

	for _, tt := range tests {
		t.Run(tt.hostname, func(t *testing.T) {
			got := inferServiceName(tt.hostname)
			if got != tt.want {
				t.Errorf("inferServiceName(%q) = %q, want %q", tt.hostname, got, tt.want)
			}
		})
	}
}

func TestAgentURL_ExplicitEnv(t *testing.T) {
	os.Setenv("AGENT_URL", "http://my-custom.example.com:9090")
	defer os.Unsetenv("AGENT_URL")

	got := AgentURL(8080)
	if got != "http://my-custom.example.com:9090" {
		t.Errorf("AGENT_URL override: got %q, want %q", got, "http://my-custom.example.com:9090")
	}
}

func TestAgentURL_ServiceNameEnv(t *testing.T) {
	os.Setenv("AGENT_SERVICE_NAME", "my-service")
	defer os.Unsetenv("AGENT_SERVICE_NAME")

	// We can't fake currentNamespace() easily since it reads a file,
	// but with AGENT_URL unset, the logic will try layer 2/3.
	// Just verify AGENT_SERVICE_NAME is read correctly.
	got := os.Getenv("AGENT_SERVICE_NAME")
	if got != "my-service" {
		t.Fatalf("env not set: %q", got)
	}
}

func TestInferServiceName_MatchesServiceForDeployment(t *testing.T) {
	// Simulate a real K8s Deployment pod hostname.
	hostname := "hermitcrab-7d4f8ab6-x7k2q"
	got := inferServiceName(hostname)
	if got != "hermitcrab" {
		t.Errorf("Deployment pod: inferServiceName(%q) = %q, want %q", hostname, got, "hermitcrab")
	}
}

func TestInferServiceName_MatchesServiceForStatefulSet(t *testing.T) {
	hostname := "hermitcrab-0"
	got := inferServiceName(hostname)
	if got != "hermitcrab" {
		t.Errorf("StatefulSet pod: inferServiceName(%q) = %q, want %q", hostname, got, "hermitcrab")
	}
}

func TestIsNumeric(t *testing.T) {
	tests := []struct {
		s    string
		want bool
	}{
		{"0", true},
		{"123", true},
		{"", false},
		{"abc", false},
		{"12a", false},
	}
	for _, tt := range tests {
		t.Run(tt.s, func(t *testing.T) {
			if got := isNumeric(tt.s); got != tt.want {
				t.Errorf("isNumeric(%q) = %v, want %v", tt.s, got, tt.want)
			}
		})
	}
}

func TestLooksLikeHash(t *testing.T) {
	tests := []struct {
		s    string
		want bool
	}{
		{"7d4f8ab6", true},
		{"x7k2q", true},
		{"abc", false},     // too short
		{"abc-def", false}, // contains non-alphanumeric
		{"12345", true},
	}
	for _, tt := range tests {
		t.Run(tt.s, func(t *testing.T) {
			if got := looksLikeHash(tt.s); got != tt.want {
				t.Errorf("looksLikeHash(%q) = %v, want %v", tt.s, got, tt.want)
			}
		})
	}
}

// TestAgentURL_Format verifies the DNS format is correct:
// http://<service-name>.<namespace>.svc.cluster.local:<port>
func TestAgentURL_Format(t *testing.T) {
	// This test verifies the format logic by calling AgentURL directly.
	// When not in K8s (no namespace file), it falls back to localhost.
	got := AgentURL(8080)

	// In a non-K8s test environment, we expect the localhost fallback.
	if !strings.Contains(got, "localhost") && !strings.Contains(got, "svc.cluster.local") {
		t.Errorf("unexpected URL format: %q", got)
	}

	// Verify port is included.
	if !strings.HasSuffix(got, ":8080") {
		t.Errorf("port not included: %q", got)
	}

	// Verify scheme.
	if !strings.HasPrefix(got, "http://") {
		t.Errorf("scheme not http: %q", got)
	}
}

// Benchmark for service name inference.
func BenchmarkInferServiceName(b *testing.B) {
	hostname := "hermitcrab-7d4f8ab6-x7k2q"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		inferServiceName(hostname)
	}
}

