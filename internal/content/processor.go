package content

import (
	"bytes"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	readability "codeberg.org/readeck/go-readability/v2"
	htmltomarkdown "github.com/JohannesKaufmann/html-to-markdown/v2"
	"github.com/JohannesKaufmann/html-to-markdown/v2/converter"

	"github.com/local/chrome-search-mcp/internal/bridge"
)

const (
	DefaultMaxChars = 12000
	MaxAllowedChars = 50000
)

// Options controls how fetched HTML is converted into LLM-friendly Markdown.
type Options struct {
	MaxChars     int
	IncludeLinks bool
}

var (
	mdImageRe       = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	mdLinkRe        = regexp.MustCompile(`\[([^\]]+)\]\((?:https?://|mailto:|/|#)[^)]*\)`)
	multiNewlineRe  = regexp.MustCompile(`\n{3,}`)
	trailingSpaceRe = regexp.MustCompile(`[ \t]+\n`)
)

// ProcessPage converts raw fetched HTML (with a plain-text fallback) into clean,
// token-efficient Markdown with metadata header and safe UTF-8 truncation.
func ProcessPage(rawURL, pageTitle, rawHTML, fallbackText string, opts Options) string {
	maxChars := opts.MaxChars
	if maxChars <= 0 {
		maxChars = DefaultMaxChars
	}
	if maxChars > MaxAllowedChars {
		maxChars = MaxAllowedChars
	}

	parsedURL, _ := url.Parse(rawURL)
	title := strings.TrimSpace(pageTitle)
	body := ""

	if strings.TrimSpace(rawHTML) != "" {
		// 1. Try Readability to isolate main article content.
		if article, err := readability.FromReader(strings.NewReader(rawHTML), parsedURL); err == nil && article.Node != nil {
			if t := strings.TrimSpace(article.Title()); t != "" && title == "" {
				title = t
			}
			var htmlBuf bytes.Buffer
			if err := article.RenderHTML(&htmlBuf); err == nil && htmlBuf.Len() > 0 {
				if md, err := toMarkdown(htmlBuf.String(), parsedURL); err == nil {
					body = md
				}
			}
		}

		// 2. Fallback: convert full HTML if readability produced very little content.
		if len(strings.TrimSpace(body)) < 80 {
			if md, err := toMarkdown(rawHTML, parsedURL); err == nil && len(strings.TrimSpace(md)) > len(strings.TrimSpace(body)) {
				body = md
			}
		}
	}

	// 3. Final fallback: plain text extracted from DOM.
	if strings.TrimSpace(body) == "" {
		body = strings.TrimSpace(fallbackText)
	}

	body = cleanMarkdown(body, opts.IncludeLinks)

	var out strings.Builder
	if title != "" {
		fmt.Fprintf(&out, "# %s\n", title)
	}
	if rawURL != "" {
		fmt.Fprintf(&out, "URL: %s\n", rawURL)
	}
	out.WriteString("\n")

	if body == "" {
		out.WriteString("(No readable text content extracted from this page.)")
		return out.String()
	}

	headerLen := utf8.RuneCountInString(out.String())
	remaining := maxChars - headerLen
	if remaining < 200 {
		remaining = 200
	}

	truncatedBody, wasTruncated := truncateRunes(body, remaining)
	out.WriteString(truncatedBody)
	if wasTruncated {
		fmt.Fprintf(&out, "\n\n... [Content truncated at %d characters. Pass a larger max_chars (up to %d) if more text is needed.]", maxChars, MaxAllowedChars)
	}

	return out.String()
}

// FormatSearchResults renders search results in a concise Markdown format
// optimized for local LLMs to read and pick URLs for web_fetch.
func FormatSearchResults(query, engine string, results []bridge.SearchItem) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Search results for %q (engine: %s, count: %d)\n\n", query, engine, len(results))
	if len(results) == 0 {
		out.WriteString("No results found. Try rephrasing the query or switching the search engine (duckduckgo, google, bing).")
		return out.String()
	}

	for i, item := range results {
		title := strings.TrimSpace(item.Title)
		if title == "" {
			title = item.URL
		}
		fmt.Fprintf(&out, "%d. **%s**\n", i+1, title)
		fmt.Fprintf(&out, "   URL: %s\n", strings.TrimSpace(item.URL))
		if snippet := strings.TrimSpace(item.Snippet); snippet != "" {
			snippet = strings.Join(strings.Fields(snippet), " ")
			fmt.Fprintf(&out, "   %s\n", snippet)
		}
		out.WriteString("\n")
	}

	return strings.TrimSpace(out.String())
}

func toMarkdown(htmlInput string, parsedURL *url.URL) (string, error) {
	var convOpts []converter.ConvertOptionFunc
	if parsedURL != nil && parsedURL.Scheme != "" && parsedURL.Host != "" {
		convOpts = append(convOpts, converter.WithDomain(parsedURL.Scheme+"://"+parsedURL.Host))
	}
	return htmltomarkdown.ConvertString(htmlInput, convOpts...)
}

func cleanMarkdown(md string, includeLinks bool) string {
	// Always remove markdown image tags to save local LLM tokens.
	md = mdImageRe.ReplaceAllStringFunc(md, func(match string) string {
		sub := mdImageRe.FindStringSubmatch(match)
		if len(sub) > 1 && strings.TrimSpace(sub[1]) != "" {
			return sub[1]
		}
		return ""
	})

	if !includeLinks {
		md = mdLinkRe.ReplaceAllString(md, "$1")
	}

	md = strings.ReplaceAll(md, "\r\n", "\n")
	md = trailingSpaceRe.ReplaceAllString(md, "\n")
	md = multiNewlineRe.ReplaceAllString(md, "\n\n")
	return strings.TrimSpace(md)
}

func truncateRunes(s string, maxRunes int) (string, bool) {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s, false
	}
	runes := []rune(s)
	cut := string(runes[:maxRunes])
	// Prefer cutting cleanly at a newline or space near the end.
	if idx := strings.LastIndexAny(cut, "\n "); idx > len(cut)*3/4 {
		cut = cut[:idx]
	}
	return strings.TrimSpace(cut), true
}
