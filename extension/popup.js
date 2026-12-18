const statusPill = document.getElementById("statusPill");
const wsUrlInput = document.getElementById("wsUrl");
const tokenInput = document.getElementById("token");
const saveBtn = document.getElementById("saveBtn");
const reconnectBtn = document.getElementById("reconnectBtn");
const logsEl = document.getElementById("logs");

function renderStatus(resp) {
  if (!resp) return;
  statusPill.textContent = resp.connected ? "CONNECTED" : "OFFLINE";
  statusPill.classList.toggle("connected", Boolean(resp.connected));

  if (document.activeElement !== wsUrlInput) {
    wsUrlInput.value = resp.wsUrl || "ws://127.0.0.1:18765/ws";
  }
  if (document.activeElement !== tokenInput) {
    tokenInput.value = resp.token || "";
  }

  if (!resp.logs || resp.logs.length === 0) {
    logsEl.textContent = "No requests yet.";
    return;
  }

  logsEl.textContent = "";
  for (const entry of resp.logs) {
    const div = document.createElement("div");
    div.className = `log-entry ${entry.ok ? "log-ok" : "log-err"}`;
    div.textContent = `[${entry.time}] ${entry.kind}: ${entry.summary}`;
    logsEl.appendChild(div);
  }
}

function refresh() {
  chrome.runtime.sendMessage({ type: "getStatus" }, (resp) => {
    if (chrome.runtime.lastError) return;
    renderStatus(resp);
  });
}

saveBtn.addEventListener("click", () => {
  chrome.runtime.sendMessage(
    {
      type: "saveConfig",
      wsUrl: wsUrlInput.value,
      token: tokenInput.value,
    },
    () => {
      setTimeout(refresh, 400);
    }
  );
});

reconnectBtn.addEventListener("click", () => {
  chrome.runtime.sendMessage({ type: "reconnect" }, () => {
    setTimeout(refresh, 400);
  });
});

refresh();
setInterval(refresh, 2000);
