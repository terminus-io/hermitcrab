package a2a

import (
	"net/http"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"

	"github.com/terminus-io/hermitcrab/internal/skill"
)

// ---------------------------------------------------------------------------
// Agent identity — hardcoded.
// ---------------------------------------------------------------------------

const (
	AgentName        = "hermitcrab"
	AgentVersion     = "0.1.0"
	AgentDescription = "A lightweight AI agent — like a hermit crab, small but capable."
	AgentProviderOrg = "terminus.io"
)

// BuildAgentCard constructs the A2A Agent Card for the given agent URL.
func BuildAgentCard(agentURL string, skillLdr *skill.Loader) *a2a.AgentCard {
	card := &a2a.AgentCard{
		Name:        AgentName,
		Description: AgentDescription,
		Version:     AgentVersion,
		SupportedInterfaces: []*a2a.AgentInterface{
			a2a.NewAgentInterface(agentURL+"/rpc", a2a.TransportProtocolJSONRPC),
		},
		DefaultInputModes:  []string{"text"},
		DefaultOutputModes: []string{"text"},
		Capabilities: a2a.AgentCapabilities{
			Streaming: true,
		},
		Provider: &a2a.AgentProvider{
			Org: AgentProviderOrg,
			URL: "https://github.com/terminus-io/hermitcrab",
		},
	}

	// Enrich with skills from the loader.
	if idx := skillLdr.Index(); idx != nil {
		for _, s := range idx.Skills {
			card.Skills = append(card.Skills, a2a.AgentSkill{
				ID:          s.Name,
				Name:        s.Name,
				Description: s.Description,
				Tags:        s.Triggers,
			})
		}
	}

	return card
}

// ---------------------------------------------------------------------------
// Server
// ---------------------------------------------------------------------------

// Server wires the A2A HTTP server using the a2a-go SDK.
type Server struct {
	handler http.Handler
}

// NewServer creates an A2A server.
func NewServer(agentURL string, executor *AgentExecutor, skillLdr *skill.Loader) *Server {
	card := BuildAgentCard(agentURL, skillLdr)
	requestHandler := a2asrv.NewHandler(executor)

	mux := http.NewServeMux()

	mux.Handle(a2asrv.WellKnownAgentCardPath, a2asrv.NewStaticAgentCardHandler(card))
	mux.Handle("/rpc", a2asrv.NewJSONRPCHandler(requestHandler))
	mux.Handle("/jsonrpc", a2asrv.NewJSONRPCHandler(requestHandler))

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ready"}`))
	})

	return &Server{handler: corsMiddleware(mux)}
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	return s.handler
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-API-Key")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
