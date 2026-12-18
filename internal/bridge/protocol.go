package bridge

import "encoding/json"

// MessageType identifies the request or control message type between
// the Go MCP server and the Chrome Extension.
type MessageType string

const (
	TypeFetch  MessageType = "fetch"
	TypeSearch MessageType = "search"
	TypePing   MessageType = "ping"
	TypePong   MessageType = "pong"
	TypeHello  MessageType = "hello"
)

// Request is sent from the Go MCP server to the Chrome Extension.
type Request struct {
	ID      string          `json:"id"`
	Type    MessageType     `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// Response is sent from the Chrome Extension back to the Go MCP server.
type Response struct {
	ID      string          `json:"id,omitempty"`
	Type    MessageType     `json:"type,omitempty"`
	OK      bool            `json:"ok"`
	Data    json.RawMessage `json:"data,omitempty"`
	Error   string          `json:"error,omitempty"`
	Version string          `json:"version,omitempty"` // populated in hello/pong
}

// FetchPayload is sent with a "fetch" request.
type FetchPayload struct {
	URL       string `json:"url"`
	WaitMs    int    `json:"waitMs"`
	TimeoutMs int    `json:"timeoutMs"`
}

// FetchResult is returned by the Chrome Extension for a "fetch" request.
type FetchResult struct {
	Title       string `json:"title"`
	FinalURL    string `json:"finalUrl"`
	HTML        string `json:"html"`
	TextContent string `json:"textContent"`
	Lang        string `json:"lang,omitempty"`
	Captcha     bool   `json:"captcha,omitempty"`
}

// SearchPayload is sent with a "search" request.
type SearchPayload struct {
	Query      string `json:"query"`
	Engine     string `json:"engine"`
	SearchURL  string `json:"searchUrl"`
	MaxResults int    `json:"maxResults"`
	WaitMs     int    `json:"waitMs"`
	TimeoutMs  int    `json:"timeoutMs"`
}

// SearchItem represents a single organic search result.
type SearchItem struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

// SearchResult is returned by the Chrome Extension for a "search" request.
type SearchResult struct {
	Engine   string       `json:"engine"`
	FinalURL string       `json:"finalUrl"`
	Results  []SearchItem `json:"results"`
	Captcha  bool         `json:"captcha,omitempty"`
}

// Status describes the current bridge and extension connection state.
type Status struct {
	Connected        bool   `json:"connected"`
	ExtensionVersion string `json:"extension_version,omitempty"`
	WSAddr           string `json:"ws_addr"`
	PendingRequests  int    `json:"pending_requests"`
	QueuedRequests   int    `json:"queued_requests"`
	MaxConcurrency   int    `json:"max_concurrency"`
}
