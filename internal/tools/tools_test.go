package tools

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/local/chrome-search-mcp/internal/bridge"
)

type mockBridge struct {
	status     bridge.Status
	fetchRes   *bridge.FetchResult
	fetchErr   error
	fetchDelay time.Duration
	fetchCalls atomic.Int32
	searchRes  *bridge.SearchResult
	searchErr  error
	lastFetch  bridge.FetchPayload
}

func (m *mockBridge) Fetch(_ context.Context, p bridge.FetchPayload) (*bridge.FetchResult, error) {
	m.fetchCalls.Add(1)
	if m.fetchDelay > 0 {
		time.Sleep(m.fetchDelay)
	}
	m.lastFetch = p
	return m.fetchRes, m.fetchErr
}

func (m *mockBridge) Search(_ context.Context, _ bridge.SearchPayload) (*bridge.SearchResult, error) {
	return m.searchRes, m.searchErr
}

func (m *mockBridge) Status() bridge.Status {
	return m.status
}

func TestValidateHTTPURL(t *testing.T) {
	valid := []string{"https://example.com", "http://localhost:8080/docs"}
	for _, u := range valid {
		if err := validateHTTPURL(u); err != nil {
			t.Errorf("expected %q to be valid, got %v", u, err)
		}
	}

	invalid := []string{"", "file:///etc/passwd", "chrome://extensions", "javascript:alert(1)", "ftp://example.com/a"}
	for _, u := range invalid {
		if err := validateHTTPURL(u); err == nil {
			t.Errorf("expected %q to be rejected", u)
		}
	}
}

func TestHandlers_WebFetchAndSearch(t *testing.T) {
	mb := &mockBridge{
		status: bridge.Status{
			Connected:        true,
			ExtensionVersion: "0.1.0",
			WSAddr:           "ws://127.0.0.1:18765/ws",
			MaxConcurrency:   3,
		},
		fetchRes: &bridge.FetchResult{
			Title:       "Test Page",
			FinalURL:    "https://example.com/test",
			HTML:        "<html><body><article><h1>Hello</h1><p>World content for local LLM testing.</p></article></body></html>",
			TextContent: "Hello World content for local LLM testing.",
		},
		searchRes: &bridge.SearchResult{
			Engine:   "duckduckgo",
			FinalURL: "https://html.duckduckgo.com/html/?q=omlx",
			Results: []bridge.SearchItem{
				{Title: "oMLX", URL: "https://example.com/omlx", Snippet: "Local MLX server."},
			},
		},
	}

	h := &handlers{
		client:      mb,
		timeout:     5 * time.Second,
		fetchCache:  newFlightCache[*bridge.FetchResult](time.Minute, 16),
		searchCache: newFlightCache[*bridge.SearchResult](time.Minute, 16),
	}

	// Test web_fetch
	res, _, err := h.webFetch(context.Background(), nil, WebFetchInput{URL: "https://example.com/test"})
	if err != nil {
		t.Fatalf("webFetch error: %v", err)
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(tc.Text, "World content") {
		t.Fatalf("unexpected webFetch result: %+v", res.Content)
	}

	// Test invalid URL scheme rejected
	_, _, err = h.webFetch(context.Background(), nil, WebFetchInput{URL: "file:///C:/Windows/win.ini"})
	if err == nil {
		t.Fatal("expected error for file:// URL")
	}

	// Test web_search
	sres, _, err := h.webSearch(context.Background(), nil, WebSearchInput{Query: "omlx"})
	if err != nil {
		t.Fatalf("webSearch error: %v", err)
	}
	stc := sres.Content[0].(*mcp.TextContent)
	if !strings.Contains(stc.Text, "https://example.com/omlx") {
		t.Fatalf("unexpected webSearch result: %s", stc.Text)
	}

	// Test browser_status
	bres, _, err := h.browserStatus(context.Background(), nil, BrowserStatusInput{})
	if err != nil {
		t.Fatalf("browserStatus error: %v", err)
	}
	btc := bres.Content[0].(*mcp.TextContent)
	if !strings.Contains(btc.Text, "CONNECTED") {
		t.Fatalf("expected CONNECTED in status, got: %s", btc.Text)
	}
}

func TestHandlers_SingleflightAndTTLCache(t *testing.T) {
	mb := &mockBridge{
		status:     bridge.Status{Connected: true},
		fetchDelay: 60 * time.Millisecond,
		fetchRes: &bridge.FetchResult{
			Title:       "Cached Page",
			FinalURL:    "https://example.com/cached",
			HTML:        "<html><body><article><h1>Cached</h1><p>Shared content across parallel calls.</p></article></body></html>",
			TextContent: "Cached Shared content",
		},
	}

	h := &handlers{
		client:      mb,
		timeout:     5 * time.Second,
		fetchCache:  newFlightCache[*bridge.FetchResult](5*time.Second, 16),
		searchCache: newFlightCache[*bridge.SearchResult](5*time.Second, 16),
	}

	// 5 parallel calls to the same URL must coalesce into a single bridge Fetch.
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, _, err := h.webFetch(context.Background(), nil, WebFetchInput{URL: "https://example.com/cached"})
			if err != nil {
				t.Errorf("webFetch error: %v", err)
				return
			}
			tc := res.Content[0].(*mcp.TextContent)
			if !strings.Contains(tc.Text, "Shared content") {
				t.Errorf("unexpected content: %s", tc.Text)
			}
		}()
	}
	wg.Wait()

	if calls := mb.fetchCalls.Load(); calls != 1 {
		t.Fatalf("expected 1 in-flight fetch call for 5 concurrent requests, got %d", calls)
	}

	// Subsequent call within TTL should hit the cache.
	if _, _, err := h.webFetch(context.Background(), nil, WebFetchInput{URL: "https://example.com/cached"}); err != nil {
		t.Fatalf("cached webFetch error: %v", err)
	}
	if calls := mb.fetchCalls.Load(); calls != 1 {
		t.Fatalf("expected TTL cache hit (still 1 call), got %d", calls)
	}
}
