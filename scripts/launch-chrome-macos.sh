#!/usr/bin/env bash
# Launch an isolated Chrome instance for chrome-search-mcp on macOS.
# Uses a dedicated --user-data-dir so cookies, logins, and sessions never mix
# with your personal Chrome profile.
#
# Usage:
#   ./scripts/launch-chrome-macos.sh [--headless]
#
# Optional environment variables:
#   CHROME_MCP_PROFILE_DIR  Custom isolated profile directory
#   CHROME_BIN              Explicit path to Chrome/Chromium binary

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
EXT_DIR="${REPO_DIR}/extension"
PROFILE_DIR="${CHROME_MCP_PROFILE_DIR:-${HOME}/.chrome-search-mcp-profile}"

HEADLESS_FLAG=""
for arg in "$@"; do
  case "$arg" in
    --headless)
      HEADLESS_FLAG="--headless=new"
      ;;
    *)
      echo "Unknown option: $arg" >&2
      echo "Usage: $0 [--headless]" >&2
      exit 1
      ;;
  esac
done

find_chrome() {
  if [[ -n "${CHROME_BIN:-}" && -x "${CHROME_BIN}" ]]; then
    echo "${CHROME_BIN}"
    return 0
  fi

  local candidates=(
    "/Applications/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing"
    "/Applications/Chromium.app/Contents/MacOS/Chromium"
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
    "/Applications/Brave Browser.app/Contents/MacOS/Brave Browser"
  )
  for bin in "${candidates[@]}"; do
    if [[ -x "$bin" ]]; then
      echo "$bin"
      return 0
    fi
  done
  return 1
}

CHROME_PATH="$(find_chrome || true)"
if [[ -z "${CHROME_PATH}" ]]; then
  echo "Error: Could not find Chrome or Chromium. Set CHROME_BIN to the executable path." >&2
  exit 1
fi

mkdir -p "${PROFILE_DIR}"

echo "Launching isolated Chrome for chrome-search-mcp..."
echo "  Binary:    ${CHROME_PATH}"
echo "  Profile:   ${PROFILE_DIR}"
echo "  Extension: ${EXT_DIR}"
echo ""
echo "Note: If your Chrome version (137+) ignores --load-extension,"
echo "open chrome://extensions in this isolated window, enable Developer Mode,"
echo "and click 'Load unpacked' -> select ${EXT_DIR} (only needed once)."

ARGS=(
  "--user-data-dir=${PROFILE_DIR}"
  "--load-extension=${EXT_DIR}"
  "--no-first-run"
  "--no-default-browser-check"
  "--disable-background-timer-throttling"
)

if [[ -n "${HEADLESS_FLAG}" ]]; then
  ARGS+=("${HEADLESS_FLAG}")
fi

exec "${CHROME_PATH}" "${ARGS[@]}" "about:blank"
