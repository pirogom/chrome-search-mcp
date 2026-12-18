const DEFAULT_WS_URL = "ws://127.0.0.1:18765/ws";
const EXT_VERSION = chrome.runtime.getManifest().version;
const ALARM_NAME = "chrome-search-mcp-keepalive";
const MAX_LOGS = 15;

let ws = null;
let connected = false;
let reconnectDelayMs = 1000;
let reconnectTimer = null;
let recentLogs = [];

async function getConfig() {
  const data = await chrome.storage.local.get({
    wsUrl: DEFAULT_WS_URL,
    token: "",
  });
  return {
    wsUrl: (data.wsUrl || DEFAULT_WS_URL).trim(),
    token: (data.token || "").trim(),
  };
}

function addLog(kind, summary, ok = true) {
  recentLogs.unshift({
    time: new Date().toLocaleTimeString(),
    kind,
    summary,
    ok,
  });
  if (recentLogs.length > MAX_LOGS) {
    recentLogs = recentLogs.slice(0, MAX_LOGS);
  }
}

function updateBadge(isConnected) {
  chrome.action.setBadgeText({ text: isConnected ? "ON" : "OFF" });
  chrome.action.setBadgeBackgroundColor({
    color: isConnected ? "#16a34a" : "#64748b",
  });
}

function buildWebSocketURL(baseUrl, token) {
  const u = new URL(baseUrl);
  u.searchParams.set("version", EXT_VERSION);
  if (token) {
    u.searchParams.set("token", token);
  }
  return u.toString();
}

function scheduleReconnect() {
  if (reconnectTimer) {
    clearTimeout(reconnectTimer);
  }
  reconnectTimer = setTimeout(() => {
    reconnectTimer = null;
    connect();
  }, reconnectDelayMs);
  reconnectDelayMs = Math.min(reconnectDelayMs * 2, 10000);
}

async function connect(force = false) {
  if (!force && ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) {
    return;
  }
  if (ws) {
    try {
      ws.close();
    } catch (_) {
      // ignore
    }
    ws = null;
  }

  let targetUrl;
  try {
    const cfg = await getConfig();
    targetUrl = buildWebSocketURL(cfg.wsUrl, cfg.token);
  } catch (err) {
    addLog("config", `Invalid WS URL: ${err.message}`, false);
    updateBadge(false);
    return;
  }

  try {
    const socket = new WebSocket(targetUrl);
    ws = socket;

    socket.addEventListener("open", () => {
      if (ws !== socket) return;
      connected = true;
      reconnectDelayMs = 1000;
      updateBadge(true);
      addLog("ws", "Connected to MCP server", true);
      sendJSON(socket, {
        type: "hello",
        ok: true,
        version: EXT_VERSION,
      });
    });

    socket.addEventListener("message", (event) => {
      if (ws !== socket) return;
      handleMessage(socket, event.data);
    });

    socket.addEventListener("close", () => {
      if (ws !== socket) return;
      connected = false;
      ws = null;
      updateBadge(false);
      scheduleReconnect();
    });

    socket.addEventListener("error", () => {
      if (ws !== socket) return;
      connected = false;
      updateBadge(false);
    });
  } catch (err) {
    connected = false;
    updateBadge(false);
    addLog("ws", `Connect error: ${err.message}`, false);
    scheduleReconnect();
  }
}

function sendJSON(socket, obj) {
  if (socket && socket.readyState === WebSocket.OPEN) {
    socket.send(JSON.stringify(obj));
  }
}

async function handleMessage(socket, raw) {
  let req;
  try {
    req = JSON.parse(raw);
  } catch (err) {
    addLog("ws", `Malformed JSON from server: ${err.message}`, false);
    return;
  }

  if (req.type === "ping") {
    sendJSON(socket, {
      id: req.id,
      type: "pong",
      ok: true,
      version: EXT_VERSION,
    });
    return;
  }

  if (req.type === "fetch") {
    try {
      const data = await handleFetch(req.payload || {});
      addLog("fetch", req.payload?.url || "", true);
      sendJSON(socket, { id: req.id, ok: true, data });
    } catch (err) {
      addLog("fetch", `${req.payload?.url || ""} (${err.message})`, false);
      sendJSON(socket, { id: req.id, ok: false, error: err.message });
    }
    return;
  }

  if (req.type === "search") {
    try {
      const data = await handleSearch(req.payload || {});
      addLog("search", `[${req.payload?.engine || "ddg"}] ${req.payload?.query || ""}`, true);
      sendJSON(socket, { id: req.id, ok: true, data });
    } catch (err) {
      addLog("search", `${req.payload?.query || ""} (${err.message})`, false);
      sendJSON(socket, { id: req.id, ok: false, error: err.message });
    }
    return;
  }

  sendJSON(socket, {
    id: req.id,
    ok: false,
    error: `Unsupported request type: ${req.type}`,
  });
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function waitForTabComplete(tabId, timeoutMs) {
  return new Promise((resolve, reject) => {
    let settled = false;
    const timer = setTimeout(() => {
      if (settled) return;
      settled = true;
      cleanup();
      // Resolve on timeout so partially loaded pages can still be extracted
      resolve();
    }, timeoutMs);

    function onUpdated(updatedTabId, changeInfo) {
      if (updatedTabId === tabId && changeInfo.status === "complete") {
        if (settled) return;
        settled = true;
        cleanup();
        resolve();
      }
    }

    function onRemoved(removedTabId) {
      if (removedTabId === tabId) {
        if (settled) return;
        settled = true;
        cleanup();
        reject(new Error("tab was closed before page finished loading"));
      }
    }

    function cleanup() {
      clearTimeout(timer);
      chrome.tabs.onUpdated.removeListener(onUpdated);
      chrome.tabs.onRemoved.removeListener(onRemoved);
    }

    chrome.tabs.onUpdated.addListener(onUpdated);
    chrome.tabs.onRemoved.addListener(onRemoved);

    chrome.tabs.get(tabId, (tab) => {
      if (chrome.runtime.lastError) return;
      if (tab && tab.status === "complete" && !settled) {
        settled = true;
        cleanup();
        resolve();
      }
    });
  });
}

async function withBackgroundTab(url, waitMs, timeoutMs, fn) {
  const effectiveTimeout = Math.max(5000, Math.min(timeoutMs || 25000, 60000));
  const settleMs = Math.max(0, Math.min(waitMs ?? 1000, 10000));

  const tab = await chrome.tabs.create({ url, active: false });
  const tabId = tab.id;

  try {
    await waitForTabComplete(tabId, Math.max(3000, effectiveTimeout - settleMs - 1000));
    if (settleMs > 0) {
      await sleep(settleMs);
    }
    return await fn(tabId);
  } finally {
    if (tabId !== undefined) {
      try {
        await chrome.tabs.remove(tabId);
      } catch (_) {
        // Tab may already be closed
      }
    }
  }
}

async function handleFetch(payload) {
  const { url, waitMs = 1000, timeoutMs = 25000 } = payload;
  if (!url || (!url.startsWith("http://") && !url.startsWith("https://"))) {
    throw new Error("Only http:// and https:// URLs are allowed");
  }

  return await withBackgroundTab(url, waitMs, timeoutMs, async (tabId) => {
    const results = await chrome.scripting.executeScript({
      target: { tabId },
      func: extractPageDOM,
    });
    if (!results || !results[0] || !results[0].result) {
      throw new Error("Failed to extract DOM from target page");
    }
    return results[0].result;
  });
}

async function handleSearch(payload) {
  const {
    engine = "duckduckgo",
    searchUrl,
    maxResults = 5,
    waitMs = 1200,
    timeoutMs = 25000,
  } = payload;

  if (!searchUrl || (!searchUrl.startsWith("http://") && !searchUrl.startsWith("https://"))) {
    throw new Error("Invalid searchUrl");
  }

  return await withBackgroundTab(searchUrl, waitMs, timeoutMs, async (tabId) => {
    const results = await chrome.scripting.executeScript({
      target: { tabId },
      func: extractSearchResultsDOM,
      args: [engine, maxResults],
    });
    if (!results || !results[0] || !results[0].result) {
      throw new Error("Failed to extract search results from page");
    }
    return results[0].result;
  });
}

// Executed inside the target page context.
function extractPageDOM() {
  const title = document.title || "";
  const finalUrl = window.location.href || "";
  const lang = document.documentElement?.lang || "";
  const bodyText = (document.body && document.body.innerText) ? document.body.innerText : "";

  const lowerTitle = title.toLowerCase();
  const lowerUrl = finalUrl.toLowerCase();
  const captcha =
    lowerTitle.includes("just a moment") ||
    lowerTitle.includes("attention required") ||
    lowerUrl.includes("/sorry/index") ||
    Boolean(document.querySelector("#cf-challenge-running, .cf-turnstile, iframe[src*='recaptcha'], iframe[src*='hcaptcha']")) &&
      bodyText.trim().length < 600;

  // Clone and strip non-content elements to keep WebSocket payload compact.
  const clone = document.documentElement.cloneNode(true);
  const removeSelectors = ["script", "style", "noscript", "svg", "canvas", "template"];
  for (const sel of removeSelectors) {
    clone.querySelectorAll(sel).forEach((el) => el.remove());
  }

  let html = clone.outerHTML || "";
  // Cap HTML at 2MB to protect memory and IPC speed.
  if (html.length > 2 * 1024 * 1024) {
    html = html.slice(0, 2 * 1024 * 1024);
  }

  return {
    title,
    finalUrl,
    html,
    textContent: bodyText.slice(0, 100000),
    lang,
    captcha,
  };
}

// Executed inside the search engine results page context.
function extractSearchResultsDOM(engine, maxResults) {
  const finalUrl = window.location.href || "";
  const title = (document.title || "").toLowerCase();
  const bodyText = (document.body?.innerText || "").toLowerCase();

  const captcha =
    finalUrl.includes("/sorry/") ||
    title.includes("unusual traffic") ||
    title.includes("just a moment") ||
    (bodyText.includes("not a robot") && bodyText.length < 1500) ||
    Boolean(document.querySelector("form#captcha-form, .g-recaptcha, .cf-turnstile"));

  if (captcha) {
    return { engine, finalUrl, results: [], captcha: true };
  }

  function unwrapURL(rawHref) {
    if (!rawHref) return "";
    try {
      const u = new URL(rawHref, window.location.origin);
      // Unwrap DuckDuckGo redirect links (/l/?uddg=...)
      if (u.hostname.includes("duckduckgo.com") && u.pathname.startsWith("/l/")) {
        const target = u.searchParams.get("uddg");
        if (target) return target;
      }
      // Unwrap Google redirect links (/url?q=...)
      if (u.hostname.includes("google.") && u.pathname === "/url") {
        const target = u.searchParams.get("q") || u.searchParams.get("url");
        if (target) return target;
      }
      return u.toString();
    } catch (_) {
      return rawHref;
    }
  }

  const items = [];
  const seen = new Set();

  function pushItem(itemTitle, rawUrl, snippet) {
    const cleanUrl = unwrapURL(rawUrl);
    if (!cleanUrl || (!cleanUrl.startsWith("http://") && !cleanUrl.startsWith("https://"))) {
      return;
    }
    if (seen.has(cleanUrl)) return;
    seen.add(cleanUrl);
    items.push({
      title: (itemTitle || "").trim(),
      url: cleanUrl,
      snippet: (snippet || "").trim(),
    });
  }

  if (engine === "duckduckgo" || engine === "ddg") {
    // html.duckduckgo.com/html/ selectors
    const htmlNodes = document.querySelectorAll(".result, .web-result");
    for (const node of htmlNodes) {
      if (items.length >= maxResults) break;
      const a = node.querySelector("a.result__a");
      if (!a) continue;
      const snippetEl = node.querySelector(".result__snippet");
      pushItem(a.textContent, a.getAttribute("href"), snippetEl?.textContent || "");
    }

    // Fallback for JS-rendered duckduckgo.com
    if (items.length === 0) {
      const articles = document.querySelectorAll("article[data-testid='result']");
      for (const art of articles) {
        if (items.length >= maxResults) break;
        const a = art.querySelector("a[data-testid='result-title-a'], h2 a");
        if (!a) continue;
        const snippetEl = art.querySelector("[data-result='snippet']");
        pushItem(a.textContent, a.getAttribute("href"), snippetEl?.textContent || "");
      }
    }
  } else if (engine === "google") {
    const containers = document.querySelectorAll("#search .g, #rso > div");
    for (const el of containers) {
      if (items.length >= maxResults) break;
      const h3 = el.querySelector("h3");
      const a = h3 ? h3.closest("a") || el.querySelector("a[href]") : null;
      if (!h3 || !a) continue;
      const snippetEl =
        el.querySelector(".VwiC3b, [data-sncf='1'], .IsZvec") ||
        el.querySelector("span em")?.parentElement;
      pushItem(h3.textContent, a.getAttribute("href"), snippetEl?.textContent || "");
    }
  } else if (engine === "bing") {
    const containers = document.querySelectorAll("#b_results li.b_algo");
    for (const el of containers) {
      if (items.length >= maxResults) break;
      const a = el.querySelector("h2 a");
      if (!a) continue;
      const snippetEl = el.querySelector(".b_caption p, p");
      pushItem(a.textContent, a.getAttribute("href"), snippetEl?.textContent || "");
    }
  }

  return {
    engine,
    finalUrl,
    results: items.slice(0, maxResults),
    captcha: false,
  };
}

// Message handler for popup UI
chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
  if (msg.type === "getStatus") {
    getConfig().then((cfg) => {
      sendResponse({
        connected,
        version: EXT_VERSION,
        wsUrl: cfg.wsUrl,
        token: cfg.token,
        logs: recentLogs,
      });
    });
    return true;
  }

  if (msg.type === "saveConfig") {
    chrome.storage.local
      .set({
        wsUrl: (msg.wsUrl || DEFAULT_WS_URL).trim(),
        token: (msg.token || "").trim(),
      })
      .then(() => {
        reconnectDelayMs = 1000;
        connect(true);
        sendResponse({ ok: true });
      });
    return true;
  }

  if (msg.type === "reconnect") {
    reconnectDelayMs = 1000;
    connect(true);
    sendResponse({ ok: true });
    return true;
  }
});

// Keepalive alarm ensures MV3 service worker wakes up and stays connected.
chrome.alarms.create(ALARM_NAME, { periodInMinutes: 0.5 });
chrome.alarms.onAlarm.addListener((alarm) => {
  if (alarm.name === ALARM_NAME && !connected) {
    connect();
  }
});

chrome.runtime.onInstalled.addListener(() => {
  updateBadge(false);
  connect();
});

chrome.runtime.onStartup.addListener(() => {
  updateBadge(false);
  connect();
});

// Initial connection when service worker starts.
updateBadge(false);
connect();
