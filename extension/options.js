const $ = (id) => document.getElementById(id);

const SETUP_PREFIX = "trk_";

function decodeSetupKey(raw) {
  const trimmed = (raw || "").trim();
  if (!trimmed.startsWith(SETUP_PREFIX)) {
    throw new Error(`Setup key must start with "${SETUP_PREFIX}".`);
  }
  let b64 = trimmed.slice(SETUP_PREFIX.length).replace(/-/g, "+").replace(/_/g, "/");
  while (b64.length % 4) b64 += "=";
  let parsed;
  try {
    parsed = JSON.parse(atob(b64));
  } catch {
    throw new Error("Setup key is malformed. Generate a new one.");
  }
  const serverUrl = (parsed.s || "").replace(/\/+$/, "");
  const token = parsed.t || "";
  if (!serverUrl || !token) throw new Error("Setup key is missing server or token.");
  let u;
  try { u = new URL(serverUrl); } catch { throw new Error("Setup key has an invalid server URL."); }
  if (u.protocol !== "https:" && u.hostname !== "localhost" && u.hostname !== "127.0.0.1") {
    throw new Error("Setup key server must use HTTPS.");
  }
  const theme = parsed.d === "dark" ? "dark" : "light";
  return { serverUrl, token, theme };
}

function setStatus(kind, msg) {
  const el = $("status");
  if (!kind) { el.replaceChildren(); el.className = ""; return; }
  el.className = `status ${kind}`;
  const dot = document.createElement("span");
  dot.className = "dot";
  const text = document.createElement("span");
  text.textContent = msg;
  el.replaceChildren(dot, text);
}

function showSummary({ serverUrl, token, theme }) {
  const sum = $("summary");
  const masked = token.slice(0, 8) + "…" + token.slice(-4);
  let host = serverUrl;
  try { host = new URL(serverUrl).host; } catch { /* keep raw */ }
  sum.replaceChildren();
  const mk = (k, v) => {
    const row = document.createElement("div");
    row.className = "kv";
    const ks = document.createElement("span"); ks.className = "k"; ks.textContent = k;
    const vs = document.createElement("span"); vs.className = "v"; vs.textContent = v;
    row.appendChild(ks); row.appendChild(vs);
    return row;
  };
  sum.appendChild(mk("Server", host));
  sum.appendChild(mk("Token", masked));
  sum.style.display = "block";
  $("connection-actions").style.display = "flex";
  $("destination-row").style.display = "flex";
  $("destination-help").style.display = "block";
  chrome.storage.local.get(["quickSaveDestination"]).then(({ quickSaveDestination }) => {
    $("destination").value = quickSaveDestination === "last" || quickSaveDestination === "none" ? quickSaveDestination : "auto";
  });
  $("theme").value = theme === "dark" ? "dark" : "light";
  document.documentElement.dataset.theme = $("theme").value;
}

function hideSummary() {
  $("summary").style.display = "none";
  $("connection-actions").style.display = "none";
  $("destination-row").style.display = "none";
  $("destination-help").style.display = "none";
}

let lastDecoded = null;

const ALL_SITES = ["https://*/*"];

const contains = (origins) => chrome.permissions.contains({ origins }).catch(() => false);

async function renderAccess() {
  const { serverUrl } = await chrome.storage.local.get(["serverUrl"]);
  $("access-card").style.display = serverUrl ? "block" : "none";
  $("all-sites").checked = await contains(ALL_SITES);
}

function validateInput() {
  const raw = $("setupKey").value;
  if (!raw.trim()) {
    setStatus(null);
    hideSummary();
    lastDecoded = null;
    $("save").disabled = true;
    return;
  }
  try {
    lastDecoded = decodeSetupKey(raw);
    setStatus("info", "Looks good — review the connection details below, then save.");
    showSummary(lastDecoded);
    $("save").disabled = false;
  } catch (err) {
    lastDecoded = null;
    hideSummary();
    setStatus("err", err.message);
    $("save").disabled = true;
  }
}

async function load() {
  const { serverUrl, token, theme } = await chrome.storage.local.get(["serverUrl", "token", "theme"]);
  if (serverUrl && token) {
    showSummary({ serverUrl, token, theme });
    setStatus("ok", "Already connected. Paste a new key to replace it.");
  }
}

async function save() {
  if (!lastDecoded) return;
  const { serverUrl, token, theme } = lastDecoded;
  $("save").disabled = true;
  $("save").textContent = "Saving…";
  try {
    const res = await fetch(`${serverUrl}/api/user/collections`, { headers: { Authorization: `Bearer ${token}` } });
    if (!res.ok) throw new Error(res.status === 401 || res.status === 403 ? "That setup key has expired or was revoked." : `Could not reach library (HTTP ${res.status}).`);
    await chrome.storage.local.set({ serverUrl, token, theme });
    setStatus("ok", "Connected. You can close this tab and use the toolbar icon.");
    $("setupKey").value = "";
    showSummary({ serverUrl, token, theme });
    renderAccess();
  } catch (err) {
    setStatus("err", err.message || "Could not save.");
  } finally {
    $("save").textContent = "Save and connect";
  }
}

async function pasteFromClipboard() {
  try {
    const text = await navigator.clipboard.readText();
    $("setupKey").value = text;
    validateInput();
  } catch {
    setStatus("err", "Clipboard access denied. Paste with Ctrl/Cmd+V instead.");
  }
}

$("setupKey").addEventListener("input", validateInput);
$("setupKey").addEventListener("paste", () => setTimeout(validateInput, 0));
$("save").addEventListener("click", save);
$("paste").addEventListener("click", pasteFromClipboard);
$("destination").addEventListener("change", () => {
  chrome.storage.local.set({ quickSaveDestination: $("destination").value });
});
$("theme").addEventListener("change", async () => {
  const theme = $("theme").value;
  document.documentElement.dataset.theme = theme;
  await chrome.storage.local.set({ theme });
});
$("disconnect").addEventListener("click", async () => {
  await chrome.storage.local.remove(["serverUrl", "token", "theme", "lastCollectionId", "lastCollectionName"]);
  $("setupKey").value = "";
  hideSummary();
  renderAccess();
  setStatus("ok", "Disconnected. Paste a setup key to reconnect.");
});

// The request must run straight from the click: browsers show permission
// prompts only while handling a user gesture.
$("all-sites").addEventListener("change", (event) => {
  const change = event.target.checked
    ? chrome.permissions.request({ origins: ALL_SITES })
    : chrome.permissions.remove({ origins: ALL_SITES });
  change.catch(() => false).finally(renderAccess);
});

load().then(renderAccess);
