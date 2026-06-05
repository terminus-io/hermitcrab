package tool

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ---------------------------------------------------------------------------
// fetch_url — fetch a URL's content
// ---------------------------------------------------------------------------

type webFetchTool struct {
	client  *http.Client
	maxSize int64 // max response body size in bytes
}

// WebFetchTool creates a web fetch tool.
func WebFetchTool() Tool {
	return &webFetchTool{
		client: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return fmt.Errorf("too many redirects")
				}
				return nil
			},
		},
		maxSize: 1 << 20, // 1 MB
	}
}

func (t *webFetchTool) Name() string        { return "fetch_url" }
func (t *webFetchTool) Description() string { return "Fetch the content of a URL as text. Returns the response body (max 1MB)." }
func (t *webFetchTool) Parameters() Parameters {
	return Parameters{
		Type: "object",
		Properties: map[string]Property{
			"url": StrParam("The URL to fetch (must be http or https)."),
		},
		Required: []string{"url"},
	}
}

func (t *webFetchTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	url, _ := args["url"].(string)
	if url == "" {
		return "", fmt.Errorf("url is required")
	}

	// Only allow http/https.
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return "", fmt.Errorf("only http and https URLs are allowed")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Sprintf("Error creating request: %v", err), nil
	}

	resp, err := t.client.Do(req)
	if err != nil {
		return fmt.Sprintf("Error fetching URL: %v", err), nil
	}
	defer resp.Body.Close()

	// Limit response size.
	body, err := io.ReadAll(io.LimitReader(resp.Body, t.maxSize))
	if err != nil {
		return fmt.Sprintf("Error reading response: %v", err), nil
	}

	// Return a summary with status code and first 5000 chars of body.
	bodyStr := string(body)
	if len(bodyStr) > 5000 {
		bodyStr = bodyStr[:5000] + fmt.Sprintf("\n... (truncated, %d bytes total)", len(body))
	}

	return fmt.Sprintf("HTTP %d\n%s", resp.StatusCode, bodyStr), nil
}
