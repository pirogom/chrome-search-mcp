package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/local/chrome-search-mcp/internal/bridge"
	"github.com/local/chrome-search-mcp/internal/httpserver"
	"github.com/local/chrome-search-mcp/internal/tools"
)

const serverVersion = "0.2.0"

func main() {
	// Strictly log to stderr so stdout remains clean for MCP JSON-RPC frames.
	logger := log.New(os.Stderr, "[chrome-search-mcp] ", log.LstdFlags)

	defaultAddr := envOrDefault("CHROME_MCP_WS_ADDR", "127.0.0.1:18765")
	defaultToken := os.Getenv("CHROME_MCP_TOKEN")
	defaultHTTPAddr := os.Getenv("CHROME_MCP_HTTP_ADDR")
	defaultHTTPToken := os.Getenv("CHROME_MCP_HTTP_TOKEN")

	wsAddr := flag.String("ws-addr", defaultAddr, "Localhost WebSocket listen address for the Chrome Extension")
	token := flag.String("token", defaultToken, "Optional shared auth token required by the Chrome Extension")
	httpAddr := flag.String("http-addr", defaultHTTPAddr, "If set (e.g. 0.0.0.0:18766), run as a Streamable HTTP/SSE MCP daemon instead of stdio")
	httpToken := flag.String("http-token", defaultHTTPToken, "Optional Bearer token required on HTTP/SSE MCP endpoints (/mcp, /sse)")
	maxConcurrency := flag.Int("max-concurrency", 3, "Maximum number of concurrent browser tabs")
	defaultTimeout := flag.Duration("default-timeout", 30*time.Second, "Per-request browser execution timeout after acquiring a concurrency slot")
	queueTimeout := flag.Duration("queue-timeout", 120*time.Second, "Maximum time a request may wait in the concurrency queue")
	searchInterval := flag.Duration("search-interval", 1*time.Second, "Minimum interval between serialized web_search requests")
	cacheTTL := flag.Duration("cache-ttl", 60*time.Second, "TTL for short-term result cache (0 to disable)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	wsBridge := bridge.NewServer(bridge.Config{
		Addr:           *wsAddr,
		Token:          *token,
		MaxConcurrency: *maxConcurrency,
		QueueTimeout:   *queueTimeout,
		ExecTimeout:    *defaultTimeout,
		SearchInterval: *searchInterval,
		Logger:         logger,
	})
	if err := wsBridge.Start(); err != nil {
		logger.Fatalf("failed to start WebSocket bridge: %v", err)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = wsBridge.Close(shutdownCtx)
	}()

	mcpServer := mcp.NewServer(&mcp.Implementation{
		Name:    "chrome-search-mcp",
		Version: serverVersion,
	}, nil)

	tools.Register(mcpServer, wsBridge, tools.Config{
		DefaultTimeout: *defaultTimeout,
		CacheTTL:       *cacheTTL,
	})

	if *httpAddr != "" {
		httpSrv := httpserver.New(mcpServer, wsBridge.Status, httpserver.Config{
			Addr:   *httpAddr,
			Token:  *httpToken,
			Logger: logger,
		})
		if err := httpSrv.Start(); err != nil {
			logger.Fatalf("failed to start HTTP MCP server: %v", err)
		}
		logger.Printf("started HTTP/SSE MCP daemon v%s", serverVersion)
		<-ctx.Done()
		logger.Printf("shutting down HTTP/SSE MCP daemon...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpSrv.Close(shutdownCtx); err != nil {
			logger.Printf("HTTP MCP server shutdown error: %v", err)
		}
		return
	}

	logger.Printf("starting stdio MCP server v%s", serverVersion)
	if err := mcpServer.Run(ctx, &mcp.StdioTransport{}); err != nil {
		logger.Fatalf("MCP server exited with error: %v", err)
	}
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
