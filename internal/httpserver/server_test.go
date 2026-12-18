package httpserver

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/local/chrome-search-mcp/internal/bridge"
	"github.com/local/chrome-search-mcp/internal/tools"
)

type stubBridge struct {
	status bridge.Status
}

func (s *stubBridge) Fetch(context.Context, bridge.FetchPayload) (*bridge.FetchResult, error) {
	return nil, bridge.ErrNotConnected
}

func (s *stubBridge) Search(context.Context, bridge.SearchPayload) (*bridge.SearchResult, error) {
	return nil, bridge.ErrNotConnected
}

func (s *stubBridge) Status() bridge.Status {
	return s.status
}

func newTestMCPServer(st bridge.Status) (*mcp.Server, func() bridge.Status) {
	sb := &stubBridge{status: st}
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "chrome-search-mcp-test",
		Version: "0.2.0",
	}, nil)
	tools.Register(srv, sb, tools.Config{DefaultTimeout: 5 * time.Second})
	return srv, sb.Status
}

func TestHealthEndpoint(t *testing.T) {
	mcpSrv, statusFn := newTestMCPServer(bridge.Status{
		Connected:        true,
		ExtensionVersion: "0.1.0",
		WSAddr:           "127.0.0.1:18765",
		MaxConcurrency:   3,
	})
	srv := New(mcpSrv, statusFn, Config{
		Addr:   "127.0.0.1:0",
		Token:  "secret-token",
		Logger: log.New(io.Discard, "", 0),
	})
	if err := srv.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	}()

	resp, err := http.Get("http://" + srv.Addr() + "/health")
	if err != nil {
		t.Fatalf("GET /health failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}

	var body struct {
		OK     bool          `json:"ok"`
		Bridge bridge.Status `json:"bridge"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode /health JSON failed: %v", err)
	}
	if !body.OK || !body.Bridge.Connected || body.Bridge.ExtensionVersion != "0.1.0" {
		t.Fatalf("unexpected health payload: %+v", body)
	}
}

func TestBearerAuthOnMCPAndSSE(t *testing.T) {
	mcpSrv, statusFn := newTestMCPServer(bridge.Status{
		Connected: true,
		WSAddr:    "127.0.0.1:18765",
	})
	srv := New(mcpSrv, statusFn, Config{
		Addr:   "127.0.0.1:0",
		Token:  "my-secret-token",
		Logger: log.New(io.Discard, "", 0),
	})
	if err := srv.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	}()

	baseURL := "http://" + srv.Addr()

	// Missing token -> 401 on /mcp and /sse
	for _, path := range []string{"/mcp", "/sse"} {
		resp, err := http.Get(baseURL + path)
		if err != nil {
			t.Fatalf("GET %s failed: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("GET %s without token: expected 401, got %d", path, resp.StatusCode)
		}
	}

	// Wrong token -> 401
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/mcp", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /mcp with wrong token failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong token, got %d", resp.StatusCode)
	}

	// Valid token via StreamableClientTransport -> connects, lists tools, calls browser_status
	httpClient := &http.Client{
		Transport: bearerRoundTripper{
			base:  http.DefaultTransport,
			token: "my-secret-token",
		},
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   baseURL + "/mcp",
		HTTPClient: httpClient,
	}, nil)
	if err != nil {
		t.Fatalf("Connect with valid token failed: %v", err)
	}
	defer session.Close()

	listRes, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if len(listRes.Tools) != 3 {
		t.Fatalf("expected 3 tools, got %d", len(listRes.Tools))
	}

	callRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "browser_status",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("CallTool browser_status failed: %v", err)
	}
	if callRes.IsError || len(callRes.Content) == 0 {
		t.Fatalf("unexpected browser_status result: %+v", callRes)
	}
}

type bearerRoundTripper struct {
	base  http.RoundTripper
	token string
}

func (rt bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+rt.token)
	return rt.base.RoundTrip(clone)
}
