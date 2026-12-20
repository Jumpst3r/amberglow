/* global signInWithBrowser, revokeSignIn, normalizeServerUrl */
const $ = (id) => document.getElementById(id);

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

function showSummary({ serverUrl, token, theme, oauth }) {
  const sum = $("summary");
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
  sum.appendChild(oauth
    ? mk("Connection", "Signed in, renews itself")
    : mk("Setup key", token.slice(0, 8) + "…" + token.slice(-4)));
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


const ALL_SITES = ["https://*/*"];

const contains = (origins) => chrome.permissions.contains({ origins }).catch(() => false);

async function renderAccess() {
  const { serverUrl } = await chrome.storage.local.get(["serverUrl"]);
  $("access-card").style.display = serverUrl ? "block" : "none";
  $("all-sites").checked = await contains(ALL_SITES);
}

async function load() {
  const { serverUrl, token, theme, oauth } = await chrome.storage.local.get(["serverUrl", "token", "theme", "oauth"]);
  if (serverUrl) $("server").value = serverUrl;
  if (serverUrl && token) {
    showSummary({ serverUrl, token, theme, oauth });
    // A setup key pasted before the extension could sign in keeps working
    // until it expires or is revoked; signing in replaces it.
    setStatus("ok", oauth ? "Signed in." : "Connected with an older setup key, which stops working when it expires. Sign in to replace it.");
  }
}

// Replaces the stored connection (a sign-in, or an older setup key). The
// sign-in it replaces, if any, is handed back to the library, and a
// different library's last-used collection is forgotten.
async function storeConnection(next) {
  const previous = await chrome.storage.local.get(["serverUrl", "oauth"]);
  if (previous.oauth) await revokeSignIn(previous.oauth);
  if (previous.serverUrl && previous.serverUrl !== next.serverUrl) {
    await chrome.storage.local.remove(["lastCollectionId", "lastCollectionName"]);
  }
  await chrome.storage.local.set(next);
}

async function signIn() {
  $("signin").disabled = true;
  $("signin").textContent = "Signing in…";
  setStatus("info", "Finish in the window that opened: sign in if asked, then allow the extension.");
  try {
    const conn = await signInWithBrowser($("server").value);
    const { theme } = await chrome.storage.local.get(["theme"]);
    await storeConnection(conn);
    $("server").value = conn.serverUrl;
    setStatus("ok", "Signed in. You can close this tab and use the toolbar icon.");
    showSummary({ ...conn, theme });
    renderAccess();
  } catch (err) {
    setStatus("err", err.message || "Sign-in didn't complete. Try again.");
  } finally {
    $("signin").disabled = false;
    $("signin").textContent = "Sign in";
  }
}

$("destination").addEventListener("change", () => {
  chrome.storage.local.set({ quickSaveDestination: $("destination").value });
});
$("theme").addEventListener("change", async () => {
  const theme = $("theme").value;
  document.documentElement.dataset.theme = theme;
  await chrome.storage.local.set({ theme });
});
$("disconnect").addEventListener("click", async () => {
  const { oauth } = await chrome.storage.local.get(["oauth"]);
  await revokeSignIn(oauth);
  await chrome.storage.local.remove(["serverUrl", "token", "oauth", "theme", "lastCollectionId", "lastCollectionName"]);
  hideSummary();
  renderAccess();
  setStatus("ok", "Disconnected. Sign in again to reconnect.");
});
$("signin").addEventListener("click", signIn);
$("server").addEventListener("keydown", (event) => {
  if (event.key === "Enter" && !$("signin").disabled) signIn();
});
$("server").addEventListener("change", () => {
  try { $("server").value = normalizeServerUrl($("server").value); } catch { /* shown on sign-in */ }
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
