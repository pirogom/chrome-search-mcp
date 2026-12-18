#!/usr/bin/env bash
# Launch Claude Code on macOS/Linux connected to a remote Mac running oMLX and chrome-search-mcp.
#
# - Points Claude Code to the remote oMLX Anthropic-compatible endpoint (ANTHROPIC_BASE_URL).
# - Loads chrome-search-mcp ONLY for this local-LLM session via --mcp-config (so normal `claude`
#   stays completely unaffected and keeps using Anthropic's built-in WebSearch/WebFetch).
# - Hides built-in WebSearch/WebFetch via --disallowedTools so the local LLM uses chrome-search MCP.
#
# Usage:
#   OMLX_MAC_HOST=192.168.0.50 ./scripts/claude-local-macos-linux.sh
#   OMLX_MAC_HOST=192.168.0.50 CHROME_MCP_HTTP_TOKEN=my-secret ./scripts/claude-local-macos-linux.sh --model qwen3-coder

set -euo pipefail

MAC_HOST="${OMLX_MAC_HOST:-192.168.0.50}"
OMLX_PORT="${OMLX_PORT:-8000}"
MCP_PORT="${CHROME_MCP_HTTP_PORT:-18766}"
HTTP_TOKEN="${CHROME_MCP_HTTP_TOKEN:-}"
MCP_CONFIG_PATH="${CLAUDE_OMLX_MCP_CONFIG:-}"

OMLX_BASE_URL="http://${MAC_HOST}:${OMLX_PORT}"
MCP_URL="http://${MAC_HOST}:${MCP_PORT}/mcp"
HEALTH_URL="http://${MAC_HOST}:${MCP_PORT}/health"

if command -v curl >/dev/null 2>&1; then
  if ! curl -fsS --max-time 3 "${HEALTH_URL}" >/dev/null 2>&1; then
    echo "Warning: Could not reach chrome-search-mcp at ${HEALTH_URL}." >&2
    echo "Make sure start-mcp-server-macos.sh is running on the Mac and port ${MCP_PORT} is open." >&2
  fi
fi

TEMP_CONFIG=""
cleanup() {
  if [[ -n "${TEMP_CONFIG}" && -f "${TEMP_CONFIG}" ]]; then
    rm -f "${TEMP_CONFIG}"
  fi
}
trap cleanup EXIT

if [[ -z "${MCP_CONFIG_PATH}" ]]; then
  TEMP_CONFIG="$(mktemp "${TMPDIR:-/tmp}/claude-chrome-search-mcp.XXXXXX.json")"
  if [[ -n "${HTTP_TOKEN}" ]]; then
    cat > "${TEMP_CONFIG}" <<EOF
{
  "mcpServers": {
    "chrome-search": {
      "type": "http",
      "url": "${MCP_URL}",
      "headers": {
        "Authorization": "Bearer ${HTTP_TOKEN}"
      }
    }
  }
}
EOF
  else
    cat > "${TEMP_CONFIG}" <<EOF
{
  "mcpServers": {
    "chrome-search": {
      "type": "http",
      "url": "${MCP_URL}"
    }
  }
}
EOF
  fi
  MCP_CONFIG_PATH="${TEMP_CONFIG}"
fi

echo "Launching Claude Code (Local oMLX + Remote chrome-search-mcp)"
echo "  oMLX API:  ${OMLX_BASE_URL}"
echo "  MCP URL:   ${MCP_URL}"
echo ""

ANTHROPIC_BASE_URL="${OMLX_BASE_URL}" \
ANTHROPIC_API_KEY="${ANTHROPIC_API_KEY:-omlx-local}" \
claude \
  --mcp-config "${MCP_CONFIG_PATH}" \
  --disallowedTools "WebSearch,WebFetch" \
  "$@"
