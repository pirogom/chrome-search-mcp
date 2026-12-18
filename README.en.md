# Chrome Search MCP (for Claude Code + oMLX / Local LLMs)

> **Language:** [한국어](README.md) | **English**

**Chrome Search MCP** is a **Go-based MCP server (`Streamable HTTP` / `SSE` / `stdio`)** paired with a **Manifest V3 Chrome Extension** that lets **Claude Code** (connected to a local LLM such as oMLX) perform real-browser web search (`web_search`) and clean web page extraction (`web_fetch`).

## Recommended Architecture (Split Server Mac + Client PC)

When your local LLM server (**Mac running oMLX**) and your development machine (**Client PC running Claude Code**) are separate machines, **connect MCP directly to Claude Code rather than oMLX**.

```text
[Client PC: Claude Code]  ──(LLM inference only: /v1/messages)─────────> [Mac: oMLX (MCP disabled)]
         │
         └──(Streamable HTTP: http://<MAC_IP>:18766/mcp)───────────────> [Mac: chrome-search-mcp daemon]
                                                                                  │ (WS 127.0.0.1:18765)
                                                                                  ▼
                                                                         [Mac: Isolated Chrome + Extension]
```

> **Why connect MCP to Claude Code instead of oMLX?**
> - If `chrome-search` is enabled in oMLX's `mcp.json` while Claude Code talks to oMLX via `/v1/messages`, oMLX injects `chrome-search__*` tool declarations into the prompt but returns the model's `tool_use` back to Claude Code without executing it—causing `No such tool available` errors.
> - Keeping **oMLX as a pure LLM inference server (MCP disabled)** and letting Claude Code connect directly to `chrome-search-mcp` avoids ghost tool injection and port conflicts.
> - Official `claude` stays completely untouched; only local-LLM sessions load `chrome-search-mcp` via `--mcp-config` and hide Anthropic's cloud-only built-in tools via `--disallowedTools "WebSearch,WebFetch"`.

---

## Key Features

- **Single Go Binary (HTTP/SSE Daemon + `stdio`)**: Pass `--http-addr 0.0.0.0:18766` to run as a LAN-accessible Streamable HTTP (`/mcp`) + legacy SSE (`/sse`) daemon, or omit it to run in standard `stdio` mode.
- **LAN Protection (Bearer Token)**: Optional `--http-token` / `CHROME_MCP_HTTP_TOKEN` enforces `Authorization: Bearer <token>` on `/mcp` and `/sse`.
- **Local-LLM-Friendly Output**: Readability main-content extraction + HTML-to-Markdown conversion + noise/link stripping + UTF-8-safe `max_chars` truncation to preserve context window budget.
- **Real Browser Rendering**: Renders JS/SPA pages in a background Chrome tab, extracts the DOM, and immediately closes the tab to prevent leaks.
- **Strict Profile Isolation**: OS launch scripts use a dedicated `--user-data-dir` so your personal Chrome cookies, logins, and history are never touched.

---

## MCP Tools

| Tool | Description | Main Parameters |
| --- | --- | --- |
| `web_search` | Search the web via a real browser and return titles, URLs, and snippets | `query` (required), `engine` (`duckduckgo` default / `google` / `bing`), `max_results` (1–10, default 5) |
| `web_fetch` | Open an HTTP/HTTPS URL, wait for JS rendering, and return clean Markdown | `url` (required), `max_chars` (default 12000), `wait_ms` (default 1000), `include_links` (default `false`) |
| `browser_status` | Check Chrome Extension WebSocket bridge connectivity and queue stats | None |

---

## 1. Build the MCP Server

Requires Go 1.24+:

```bash
# Build for current OS
CGO_ENABLED=0 go build -o dist/chrome-search-mcp ./cmd/chrome-search-mcp

# Cross-compile for macOS (Apple Silicon) from Linux/macOS
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o dist/chrome-search-mcp-darwin-arm64 ./cmd/chrome-search-mcp

# Cross-compile for macOS (Apple Silicon) from Windows PowerShell
$env:CGO_ENABLED="0"; $env:GOOS="darwin"; $env:GOARCH="arm64"; go build -o dist\chrome-search-mcp-darwin-arm64 .\cmd\chrome-search-mcp
```

---

## 2. Server Setup (Mac)

### 2-1. Disable `chrome-search` MCP in oMLX
- Use oMLX strictly as an LLM inference server (`/v1/messages`).
- If `chrome-search` was previously added to oMLX's `mcp.json`, set `"enabled": false` or remove it, then restart oMLX.
- Ensure oMLX is bound to your LAN interface (e.g., `0.0.0.0:8000`).

### 2-2. Launch Isolated Chrome (Mac)
```bash
chmod +x scripts/launch-chrome-macos.sh
./scripts/launch-chrome-macos.sh
```
- Default isolated profile directory: `~/.chrome-search-mcp-profile`

> **Chrome 137+ Note**
> Recent stable Google Chrome releases may ignore `--load-extension` for security reasons (Chromium and Chrome for Testing still auto-load it).
> If the extension does not appear automatically, do this **once inside the isolated Chrome window**:
> 1. Open `chrome://extensions`
> 2. Enable **Developer mode** (top right)
> 3. Click **Load unpacked** and select this repository's `extension/` directory
>
> Once loaded, it persists permanently inside that `--user-data-dir` profile.

### 2-3. Start the `chrome-search-mcp` HTTP/SSE Daemon (Mac)
Use [scripts/start-mcp-server-macos.sh](scripts/start-mcp-server-macos.sh) to expose the MCP daemon on your LAN:

```bash
chmod +x scripts/start-mcp-server-macos.sh

# Recommended: protect LAN access with a Bearer token
CHROME_MCP_HTTP_TOKEN="my-secret-token" ./scripts/start-mcp-server-macos.sh
```

On startup, it prints the active endpoints:
- `MCP Endpoint`: `http://<MAC_IP>:18766/mcp` (Streamable HTTP for Claude Code)
- `SSE Endpoint`: `http://<MAC_IP>:18766/sse` (legacy SSE compatibility)
- `Health Check`: `http://<MAC_IP>:18766/health`

> **macOS Firewall Note:** If macOS Firewall is enabled, click **Allow** when prompted for incoming network connections.

---

## 3. Client Setup (Claude Code)

First, verify connectivity from your client PC:

```bash
curl http://<MAC_IP>:18766/health
```
Confirm `"connected": true` in the JSON response (meaning the Chrome Extension is connected on the Mac).

### Option A: Use the Provided Launcher Scripts (Recommended)

These scripts attach `chrome-search-mcp` and hide built-in `WebSearch`/`WebFetch` **only for the local-LLM session**, leaving your regular `claude` command completely untouched.

#### Windows (PowerShell) — [scripts/claude-local-windows.ps1](scripts/claude-local-windows.ps1)
```powershell
.\scripts\claude-local-windows.ps1 -MacHost "192.168.0.50" -HttpToken "my-secret-token"

# Specify a model or pass extra Claude Code flags
.\scripts\claude-local-windows.ps1 -MacHost "192.168.0.50" -HttpToken "my-secret-token" -Model "qwen3-coder"
```
Add a helper function to your PowerShell profile (`$PROFILE`) to run `claude-local` from anywhere:
```powershell
function claude-local {
    & "C:\path\to\chrome-search-mcp\scripts\claude-local-windows.ps1" `
        -MacHost "192.168.0.50" `
        -HttpToken "my-secret-token" @args
}
```

#### macOS / Linux — [scripts/claude-local-macos-linux.sh](scripts/claude-local-macos-linux.sh)
```bash
chmod +x scripts/claude-local-macos-linux.sh
OMLX_MAC_HOST="192.168.0.50" CHROME_MCP_HTTP_TOKEN="my-secret-token" ./scripts/claude-local-macos-linux.sh
```
Shell alias example (`~/.zshrc` or `~/.bashrc`):
```bash
alias claude-local='OMLX_MAC_HOST="192.168.0.50" CHROME_MCP_HTTP_TOKEN="my-secret-token" /path/to/chrome-search-mcp/scripts/claude-local-macos-linux.sh'
```

### Option B: Pass `--mcp-config` Directly

Copy [claude-mcp.example.json](claude-mcp.example.json) to `~/.claude/omlx-mcp.json` and replace `YOUR_MAC_IP` and `YOUR_SECRET_TOKEN`:

```json
{
  "mcpServers": {
    "chrome-search": {
      "type": "http",
      "url": "http://192.168.0.50:18766/mcp",
      "headers": {
        "Authorization": "Bearer my-secret-token"
      }
    }
  }
}
```

Then launch Claude Code:
```bash
ANTHROPIC_BASE_URL="http://192.168.0.50:8000" \
ANTHROPIC_API_KEY="omlx-local" \
claude --mcp-config ~/.claude/omlx-mcp.json --disallowedTools "WebSearch,WebFetch"
```

### (Optional) Auto-Allow Tool Calls Without Prompts
Add the following permissions to `~/.claude/settings.json` on your client PC:

```json
{
  "permissions": {
    "allow": [
      "mcp__chrome-search__web_search",
      "mcp__chrome-search__web_fetch",
      "mcp__chrome-search__browser_status"
    ]
  }
}
```

> **Verification:** Inside a Claude Code session, run `/mcp` and verify that `chrome-search` shows as `connected` with 3 tools (`web_search`, `web_fetch`, `browser_status`).

---

## (Note) Local `stdio` Mode

To run as a local single-process `stdio` MCP server instead of an HTTP daemon, simply omit `--http-addr`.

Remember: **when using Claude Code with oMLX, always keep `chrome-search` disabled in oMLX's own MCP configuration.**

---

## CLI Flags & Security

- `--http-addr` / `CHROME_MCP_HTTP_ADDR`: When set (e.g., `0.0.0.0:18766`), runs in HTTP/SSE daemon mode; otherwise runs in `stdio` mode
- `--http-token` / `CHROME_MCP_HTTP_TOKEN`: Optional Bearer auth token for `/mcp` and `/sse` (`Authorization: Bearer <token>`, recommended when listening on LAN)
- `--ws-addr` / `CHROME_MCP_WS_ADDR`: Localhost WebSocket bridge address for the Chrome Extension (default: `127.0.0.1:18765`, keep loopback-only)
- `--token` / `CHROME_MCP_TOKEN`: Optional shared auth token for the Chrome Extension WebSocket (must match the `Auth Token` field in the extension popup)
- `--max-concurrency`: Maximum concurrent browser tabs (default: `3`)
- `--default-timeout`: Per-request browser execution timeout after acquiring a concurrency slot (default: `30s`)
- `--queue-timeout`: Maximum time a request may wait in the concurrency queue (default: `120s`)
- `--search-interval`: Minimum interval between serialized `web_search` requests (default: `1s`, helps avoid anti-bot rate limits)
- `--cache-ttl`: Short-term result cache TTL (default: `60s`, `0` to disable; concurrent identical requests are automatically deduplicated via `singleflight`)

## Tests

```bash
go test -v ./...
```
