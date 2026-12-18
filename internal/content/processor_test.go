package content

import (
	"strings"
	"testing"

	"github.com/local/chrome-search-mcp/internal/bridge"
)

func TestProcessPage_ArticleExtractionAndLinkStripping(t *testing.T) {
	html := `<!doctype html>
<html>
<head><title>Go MCP Guide</title></head>
<body>
  <nav><a href="/home">Home</a><a href="/about">About</a></nav>
  <article>
    <h1>Building MCP Servers in Go</h1>
    <p>This is a comprehensive guide to building a <a href="https://example.com/mcp">Model Context Protocol</a> server in Go for local LLMs like oMLX.</p>
    <p>It extracts clean readable markdown so that small context windows are used efficiently without HTML boilerplate or navigation clutter.</p>
    <img src="https://example.com/banner.png" alt="Architecture Diagram" />
  </article>
  <footer>Copyright 2026 Example</footer>
</body>
</html>`

	got := ProcessPage("https://example.com/guide", "Go MCP Guide", html, "", Options{
		MaxChars:     5000,
		IncludeLinks: false,
	})

	if !strings.Contains(got, "# Go MCP Guide") {
		t.Fatalf("expected title header, got:\n%s", got)
	}
	if !strings.Contains(got, "URL: https://example.com/guide") {
		t.Fatalf("expected URL header, got:\n%s", got)
	}
	if !strings.Contains(got, "Model Context Protocol") {
		t.Fatalf("expected article body text, got:\n%s", got)
	}
	if strings.Contains(got, "(https://example.com/mcp)") {
		t.Fatalf("expected links to be stripped when IncludeLinks=false, got:\n%s", got)
	}
	if strings.Contains(got, "banner.png") {
		t.Fatalf("expected image URLs to be stripped, got:\n%s", got)
	}

	gotWithLinks := ProcessPage("https://example.com/guide", "Go MCP Guide", html, "", Options{
		MaxChars:     5000,
		IncludeLinks: true,
	})
	if !strings.Contains(gotWithLinks, "https://example.com/mcp") {
		t.Fatalf("expected link URL when IncludeLinks=true, got:\n%s", gotWithLinks)
	}
}

func TestProcessPage_TruncationUTF8(t *testing.T) {
	korean := strings.Repeat("로컬 LLM을 위한 웹 검색 테스트 문장입니다. ", 40)
	got := ProcessPage("https://example.com/ko", "한국어 테스트", "", korean, Options{
		MaxChars: 300,
	})

	if !strings.Contains(got, "Content truncated") {
		t.Fatalf("expected truncation notice, got:\n%s", got)
	}
	if !strings.Contains(got, "로컬 LLM") {
		t.Fatalf("expected preserved Korean text, got:\n%s", got)
	}
}

func TestFormatSearchResults(t *testing.T) {
	items := []bridge.SearchItem{
		{Title: "oMLX GitHub", URL: "https://github.com/example/omlx", Snippet: "Apple Silicon MLX inference server."},
		{Title: "Go MCP SDK", URL: "https://github.com/modelcontextprotocol/go-sdk", Snippet: "Official Go SDK for MCP."},
	}
	out := FormatSearchResults("omlx mcp", "duckduckgo", items)
	if !strings.Contains(out, `Search results for "omlx mcp" (engine: duckduckgo, count: 2)`) {
		t.Fatalf("unexpected header:\n%s", out)
	}
	if !strings.Contains(out, "1. **oMLX GitHub**") || !strings.Contains(out, "https://github.com/modelcontextprotocol/go-sdk") {
		t.Fatalf("missing expected result items:\n%s", out)
	}
}
