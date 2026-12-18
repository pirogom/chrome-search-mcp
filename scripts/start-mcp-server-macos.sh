#!/usr/bin/env bash
# Start chrome-search-mcp as a LAN-accessible Streamable HTTP/SSE MCP daemon on macOS.
# Run this on the Mac where oMLX and the isolated Chrome instance are running.
#
# Usage:
#   ./scripts/start-mcp-server-macos.sh
#
# Optional environment variables:
#   CHROME_MCP_BIN          Path to chrome-search-mcp binary (auto-detected by default)
#   CHROME_MCP_HTTP_ADDR    HTTP listen address (default: 0.0.0.0:18766)
#   CHROME_MCP_HTTP_TOKEN   Optional Bearer token for /mcp and /sse (recommended on LAN)
#   CHROME_MCP_WS_ADDR      Chrome Extension WebSocket address (default: 127.0.0.1:18765)
#   CHROME_MCP_TOKEN        Optional auth token for Chrome Extension WebSocket

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

HTTP_ADDR="${CHROME_MCP_HTTP_ADDR:-0.0.0.0:18766}"
WS_ADDR="${CHROME_MCP_WS_ADDR:-127.0.0.1:18765}"
HTTP_TOKEN="${CHROME_MCP_HTTP_TOKEN:-}"

find_binary() {
  if [[ -n "${CHROME_MCP_BIN:-}" && -x "${CHROME_MCP_BIN}" ]]; then
    echo "${CHROME_MCP_BIN}"
    return 0
  fi

  local candidates=(
    "${REPO_DIR}/dist/chrome-search-mcp"
    "${REPO_DIR}/dist/chrome-search-mcp-darwin-arm64"
    "${REPO_DIR}/dist/chrome-search-mcp-darwin-amd64"
  )
  for bin in "${candidates[@]}"; do
    if [[ -x "$bin" ]]; then
      echo "$bin"
      return 0
    fi
  done
  return 1
}

BIN_PATH="$(find_binary || true)"
if [[ -z "${BIN_PATH}" ]]; then
  echo "Error: chrome-search-mcp binary not found in ${REPO_DIR}/dist/." >&2
  echo "Build it first: CGO_ENABLED=0 go build -o dist/chrome-search-mcp ./cmd/chrome-search-mcp" >&2
  exit 1
fi

LAN_IP="$(ipconfig getifaddr en0 2>/dev/null || ipconfig getifaddr en1 2>/dev/null || echo '<YOUR_MAC_IP>')"
HTTP_PORT="${HTTP_ADDR##*:}"

echo "Starting chrome-search-mcp HTTP/SSE daemon..."
echo "  Binary:        ${BIN_PATH}"
echo "  WS Bridge:     ws://${WS_ADDR}/ws (local Chrome Extension)"
echo "  MCP Endpoint:  http://${LAN_IP}:${HTTP_PORT}/mcp"
echo "  SSE Endpoint:  http://${LAN_IP}:${HTTP_PORT}/sse"
echo "  Health Check:  http://${LAN_IP}:${HTTP_PORT}/health"
if [[ -n "${HTTP_TOKEN}" ]]; then
  echo "  Auth:          Bearer token enabled"
else
  echo "  Auth:          DISABLED (set CHROME_MCP_HTTP_TOKEN to protect LAN access)"
fi
echo ""

ARGS=(
  "--ws-addr" "${WS_ADDR}"
  "--http-addr" "${HTTP_ADDR}"
  "--default-timeout" "30s"
)

if [[ -n "${HTTP_TOKEN}" ]]; then
  ARGS+=("--http-token" "${HTTP_TOKEN}")
fi

exec "${BIN_PATH}" "${ARGS[@]}" "$@"
