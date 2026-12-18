package httpserver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/local/chrome-search-mcp/internal/bridge"
)

// Config configures the HTTP/SSE MCP daemon server.
type Config struct {
	Addr           string
	Token          string
	SessionTimeout time.Duration
	Logger         *log.Logger
}

// Server exposes an MCP server over Streamable HTTP (/mcp) and legacy SSE (/sse),
// alongside an unauthenticated /health endpoint for connectivity checks.
type Server struct {
	cfg        Config
	logger     *log.Logger
	httpServer *http.Server
	listener   net.Listener
}

// New creates a new HTTP/SSE MCP Server.
func New(mcpServer *mcp.Server, statusFn func() bridge.Status, cfg Config) *Server {
	if cfg.Addr == "" {
		cfg.Addr = "0.0.0.0:18766"
	}
	if cfg.SessionTimeout <= 0 {
		cfg.SessionTimeout = 30 * time.Minute
	}
	logger := cfg.Logger
	if logger == nil {
		logger = log.Default()
	}

	streamableHandler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return mcpServer },
		&mcp.StreamableHTTPOptions{
			SessionTimeout: cfg.SessionTimeout,
		},
	)
	sseHandler := mcp.NewSSEHandler(
		func(*http.Request) *mcp.Server { return mcpServer },
		nil,
	)

	mux := http.NewServeMux()
	mux.Handle("/mcp", requireBearerToken(cfg.Token, streamableHandler))
	mux.Handle("/sse", requireBearerToken(cfg.Token, sseHandler))
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var st bridge.Status
		if statusFn != nil {
			st = statusFn()
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":     true,
			"bridge": st,
		})
	})

	return &Server{
		cfg:    cfg,
		logger: logger,
		httpServer: &http.Server{
			Handler:           mux,
			ReadHeaderTimeout: 10 * time.Second,
		},
	}
}

// Start binds the TCP listener and begins serving requests in the background.
func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", s.cfg.Addr, err)
	}
	s.listener = ln
	s.cfg.Addr = ln.Addr().String()

	go func() {
		if err := s.httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logger.Printf("HTTP MCP server error: %v", err)
		}
	}()

	s.logger.Printf("HTTP MCP server listening on http://%s (endpoints: /mcp, /sse, /health)", s.cfg.Addr)
	if s.cfg.Token != "" {
		s.logger.Printf("HTTP MCP bearer token authentication enabled")
	} else if !isLoopbackListenAddr(s.cfg.Addr) {
		s.logger.Printf("WARNING: listening on non-loopback address %s without --http-token; consider setting CHROME_MCP_HTTP_TOKEN", s.cfg.Addr)
	}
	return nil
}

// Addr returns the actual bound address (useful when binding port 0 in tests).
func (s *Server) Addr() string {
	return s.cfg.Addr
}

// Close gracefully shuts down the HTTP server.
func (s *Server) Close(ctx context.Context) error {
	if s.httpServer == nil {
		return nil
	}
	return s.httpServer.Shutdown(ctx)
}

func requireBearerToken(token string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	expected := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const prefix = "Bearer "
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, prefix) {
			unauthorized(w)
			return
		}
		provided := []byte(strings.TrimSpace(strings.TrimPrefix(auth, prefix)))
		if subtle.ConstantTimeCompare(provided, expected) != 1 {
			unauthorized(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="chrome-search-mcp"`)
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}

func isLoopbackListenAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
