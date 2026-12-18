package tools

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/local/chrome-search-mcp/internal/bridge"
	"github.com/local/chrome-search-mcp/internal/content"
)

// Config configures tool defaults, timeouts, and caching.
type Config struct {
	DefaultTimeout time.Duration
	CacheTTL       time.Duration
}

// WebSearchInput defines parameters for the web_search tool.
type WebSearchInput struct {
	Query      string `json:"query" jsonschema:"Search query string"`
	Engine     string `json:"engine,omitempty" jsonschema:"Search engine to use: duckduckgo (default), google, or bing"`
	MaxResults int    `json:"max_results,omitempty" jsonschema:"Maximum number of search results to return (1-10, default 5)"`
}

// WebFetchInput defines parameters for the web_fetch tool.
type WebFetchInput struct {
	URL          string `json:"url" jsonschema:"HTTP or HTTPS URL of the web page to fetch"`
	MaxChars     int    `json:"max_chars,omitempty" jsonschema:"Maximum characters of extracted markdown to return (default 12000, max 50000)"`
	WaitMs       int    `json:"wait_ms,omitempty" jsonschema:"Extra milliseconds to wait after page load for dynamic JS rendering (default 1000, max 10000)"`
	IncludeLinks bool   `json:"include_links,omitempty" jsonschema:"Whether to preserve markdown hyperlinks in output (default false to save tokens)"`
}

// BrowserStatusInput is an empty input object for browser_status.
type BrowserStatusInput struct{}

// Register registers web_search, web_fetch, and browser_status on the MCP server.
func Register(server *mcp.Server, client bridge.Client, cfg Config) {
	if cfg.DefaultTimeout <= 0 {
		cfg.DefaultTimeout = 30 * time.Second
	}
	if cfg.CacheTTL < 0 {
		cfg.CacheTTL = 0
	}

	h := &handlers{
		client:      client,
		timeout:     cfg.DefaultTimeout,
		fetchCache:  newFlightCache[*bridge.FetchResult](cfg.CacheTTL, 128),
		searchCache: newFlightCache[*bridge.SearchResult](cfg.CacheTTL, 128),
	}

	mcp.AddTool(server, &mcp.Tool{
		Name:        "web_search",
		Description: "Search the web using an isolated Chrome browser and return a concise list of titles, URLs, and snippets. Use web_fetch on returned URLs to read full page content.",
	}, h.webSearch)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "web_fetch",
		Description: "Open an HTTP/HTTPS URL in an isolated Chrome browser, wait for JS rendering, extract the main readable content as clean Markdown, and close the tab.",
	}, h.webFetch)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "browser_status",
		Description: "Check whether the Chrome Extension bridge is connected and ready to handle web_search and web_fetch requests.",
	}, h.browserStatus)
}

type handlers struct {
	client      bridge.Client
	timeout     time.Duration
	fetchCache  *flightCache[*bridge.FetchResult]
	searchCache *flightCache[*bridge.SearchResult]
}

func (h *handlers) webSearch(ctx context.Context, _ *mcp.CallToolRequest, input WebSearchInput) (*mcp.CallToolResult, any, error) {
	query := strings.TrimSpace(input.Query)
	if query == "" {
		return nil, nil, errors.New("query must not be empty")
	}

	engine := strings.ToLower(strings.TrimSpace(input.Engine))
	if engine == "" {
		engine = "duckduckgo"
	}

	searchURL, err := buildSearchURL(engine, query)
	if err != nil {
		return nil, nil, err
	}

	maxResults := input.MaxResults
	if maxResults <= 0 {
		maxResults = 5
	}
	if maxResults > 10 {
		maxResults = 10
	}

	cacheKey := fmt.Sprintf("%s|%d|%s", engine, maxResults, strings.ToLower(query))
	res, err := h.searchCache.Do(
		ctx,
		cacheKey,
		func(r *bridge.SearchResult) bool { return r != nil && !r.Captcha },
		func(runCtx context.Context) (*bridge.SearchResult, error) {
			return h.client.Search(runCtx, bridge.SearchPayload{
				Query:      query,
				Engine:     engine,
				SearchURL:  searchURL,
				MaxResults: maxResults,
				WaitMs:     1200,
				TimeoutMs:  int(h.timeout.Milliseconds()),
			})
		},
	)
	if err != nil {
		return nil, nil, formatBridgeError(err, h.client.Status())
	}

	if res.Captcha {
		return nil, nil, fmt.Errorf(
			"search engine %q requested human verification (CAPTCHA). Try calling web_search with engine=\"duckduckgo\" or engine=\"bing\", or check the isolated Chrome window",
			engine,
		)
	}

	text := content.FormatSearchResults(query, engine, res.Results)
	return textResult(text), nil, nil
}

func (h *handlers) webFetch(ctx context.Context, _ *mcp.CallToolRequest, input WebFetchInput) (*mcp.CallToolResult, any, error) {
	rawURL := strings.TrimSpace(input.URL)
	if err := validateHTTPURL(rawURL); err != nil {
		return nil, nil, err
	}

	waitMs := input.WaitMs
	if waitMs < 0 {
		waitMs = 0
	}
	if waitMs == 0 {
		waitMs = 1000
	}
	if waitMs > 10000 {
		waitMs = 10000
	}

	maxChars := input.MaxChars
	if maxChars <= 0 {
		maxChars = content.DefaultMaxChars
	}
	if maxChars > content.MaxAllowedChars {
		maxChars = content.MaxAllowedChars
	}

	res, err := h.fetchCache.Do(
		ctx,
		rawURL,
		func(r *bridge.FetchResult) bool { return r != nil && !r.Captcha },
		func(runCtx context.Context) (*bridge.FetchResult, error) {
			return h.client.Fetch(runCtx, bridge.FetchPayload{
				URL:       rawURL,
				WaitMs:    waitMs,
				TimeoutMs: int(h.timeout.Milliseconds()),
			})
		},
	)
	if err != nil {
		return nil, nil, formatBridgeError(err, h.client.Status())
	}

	if res.Captcha {
		return nil, nil, fmt.Errorf(
			"the target page (%s) displayed a human verification / anti-bot challenge and could not be read automatically",
			res.FinalURL,
		)
	}

	finalURL := res.FinalURL
	if finalURL == "" {
		finalURL = rawURL
	}

	md := content.ProcessPage(finalURL, res.Title, res.HTML, res.TextContent, content.Options{
		MaxChars:     maxChars,
		IncludeLinks: input.IncludeLinks,
	})
	return textResult(md), nil, nil
}

func (h *handlers) browserStatus(_ context.Context, _ *mcp.CallToolRequest, _ BrowserStatusInput) (*mcp.CallToolResult, any, error) {
	st := h.client.Status()
	var b strings.Builder
	if st.Connected {
		fmt.Fprintf(&b, "Status: CONNECTED\n")
		if st.ExtensionVersion != "" {
			fmt.Fprintf(&b, "Extension Version: %s\n", st.ExtensionVersion)
		}
	} else {
		fmt.Fprintf(&b, "Status: DISCONNECTED\n")
	}
	fmt.Fprintf(&b, "Bridge WebSocket: %s\n", st.WSAddr)
	fmt.Fprintf(&b, "Active Requests: %d / %d (Queued: %d)\n", st.PendingRequests, st.MaxConcurrency, st.QueuedRequests)
	if !st.Connected {
		b.WriteString("\nTo connect, launch the isolated Chrome instance using one of the scripts in ./scripts/ and ensure the Chrome Search MCP extension is loaded.")
	}
	return textResult(b.String()), nil, nil
}

func buildSearchURL(engine, query string) (string, error) {
	q := url.QueryEscape(query)
	switch engine {
	case "duckduckgo", "ddg":
		return "https://html.duckduckgo.com/html/?q=" + q, nil
	case "google":
		return "https://www.google.com/search?q=" + q + "&hl=en", nil
	case "bing":
		return "https://www.bing.com/search?q=" + q, nil
	default:
		return "", fmt.Errorf("unsupported search engine %q (supported: duckduckgo, google, bing)", engine)
	}
}

func validateHTTPURL(raw string) error {
	if raw == "" {
		return errors.New("url must not be empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("unsupported url scheme %q: only http and https are allowed", u.Scheme)
	}
	if u.Host == "" {
		return errors.New("url must include a host")
	}
	return nil
}

func formatBridgeError(err error, st bridge.Status) error {
	if errors.Is(err, bridge.ErrNotConnected) {
		return fmt.Errorf("chrome extension is not connected to %s; please start the isolated Chrome browser with the extension loaded", st.WSAddr)
	}
	return err
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: text},
		},
	}
}
