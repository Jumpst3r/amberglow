// Service worker: downloads a PDF with the user's browser session and uploads
// it to the Amberglow backend. Only the extension's own pages (popup,
// options) talk to it; no web page, the library included, can ask it for
// anything.
//
// Network policy. The extension makes no request on its own: nothing is
// fetched while the user browses. A site is contacted only when the user saves
// from it (popup, keyboard shortcut or link menu), and only if the user has
// granted the extension access to that site. Access is requested per site at
// the first save, or once for all sites from the options page. Without it the
// extension refuses to fetch rather than trying.

const MAX_PDF_BYTES = 200 * 1024 * 1024;
const FETCH_TIMEOUT_MS = 120_000;
const PENDING_LINK_TTL_MS = 2 * 60_000;
// Versions up to 0.4 registered a content script on the library site under
// this id; it is removed on update.
const LEGACY_BRIDGE_ID = "techno-rag-bridge";

// Chrome runs this as a service worker; Firefox loads shared.js and oauth.js
// first from background.scripts, where importScripts does not exist.
if (typeof importScripts === "function") importScripts("shared.js", "oauth.js");
/* global parseWebUrl, sitePattern, refreshAccessToken, accessTokenNeedsRefresh */

// ---- helpers ---------------------------------------------------------------

// One renewal at a time: the refresh token is replaced on every use, so two
// requests renewing at once would each spend it.
let renewing = null;

// Renews a signed-in connection's access token and stores the new tokens.
// A sign-in the library has ended is forgotten, so the popup asks to sign in
// again; a library that can't be reached ends nothing.
function renewAccessToken() {
  if (!renewing) {
    renewing = (async () => {
      const { oauth } = await chrome.storage.local.get(["oauth"]);
      if (!oauth?.refreshToken) return "";
      const next = await refreshAccessToken(oauth);
      if (!next) {
        await chrome.storage.local.remove(["token", "oauth"]);
        return "";
      }
      await chrome.storage.local.set(next);
      return next.token;
    })().finally(() => { renewing = null; });
  }
  return renewing;
}

async function getConfig() {
  const { serverUrl, token, oauth } = await chrome.storage.local.get(["serverUrl", "token", "oauth"]);
  let current = token || "";
  if (current && accessTokenNeedsRefresh(oauth)) {
    try {
      current = await renewAccessToken();
    } catch { /* offline: try the old token, and renew on its 401 */ }
  }
  return { serverUrl: (serverUrl || "").replace(/\/+$/, ""), token: current, signedIn: !!oauth };
}

async function hasSiteAccess(raw) {
  const pattern = sitePattern(raw);
  if (!pattern) return false;
  try {
    return await chrome.permissions.contains({ origins: [pattern] });
  } catch {
    return false;
  }
}

function codedError(code, message) {
  const err = new Error(message);
  err.code = code;
  return err;
}

const notConfigured = () => codedError("NOT_CONFIGURED", "Extension is not configured. Open the options page.");
const authExpired = () => codedError("AUTH_REQUIRED", "Your library connection has expired.");

async function api(path, init = {}) {
  const { serverUrl, token, signedIn } = await getConfig();
  if (!serverUrl || !token) throw notConfigured();
  const send = (bearer) => fetch(`${serverUrl}${path}`, {
    ...init,
    headers: { ...(init.headers || {}), Authorization: `Bearer ${bearer}` },
  });
  let res = await send(token);
  // A signed-in connection whose access token was refused (it ran out while
  // the worker slept, or the clock is off) renews it once and tries again.
  // A pasted setup key has nothing to renew.
  if (res.status === 401 && signedIn) {
    const renewed = await renewAccessToken().catch(() => "");
    if (renewed) res = await send(renewed);
  }
  const text = await res.text();
  let data = {};
  try { data = JSON.parse(text); } catch { /* not JSON */ }
  return { res, data };
}

// ---- PDF download ----------------------------------------------------------

const NOT_PDF_TYPE = /^(text|image|video|audio)\//i;
const tooLarge = () => new Error("PDF exceeds the 200 MB upload limit.");
const notPdf = () => new Error("This link doesn't lead to a PDF.");

// Starts the download and returns the response once its headers are in,
// after any redirects. Every hop must be a site the user granted: a redirect
// to another host fails here (no CORS access), and the final URL is checked
// again before any byte is read.
async function openPdf(url, { signal } = {}) {
  const u = parseWebUrl(url);
  if (!u) throw codedError("BAD_URL", "Only PDFs served over HTTPS can be saved.");
  if (!(await hasSiteAccess(url))) throw codedError("NEEDS_PERMISSION", `Allow the extension to access ${u.hostname} first.`);
  let res;
  try {
    // The user's cookies are included so paywalled or VPN-gated PDFs work.
    res = await fetch(url, { credentials: "include", signal });
  } catch (err) {
    if (err.name === "AbortError") throw err;
    throw codedError("FETCH_BLOCKED", "Couldn't download the PDF. If it redirects to another site, open the PDF itself and save it from there.");
  }
  const final = parseWebUrl(res.url) || u;
  if (!(await hasSiteAccess(final.href))) {
    res.body?.cancel().catch(() => {});
    throw codedError("FETCH_BLOCKED", `The PDF redirects to ${final.hostname}, which the extension can't access.`);
  }
  if (!res.ok) throw new Error(`Download failed: HTTP ${res.status}`);
  const ct = res.headers.get("Content-Type") || "";
  if (NOT_PDF_TYPE.test(ct)) { res.body?.cancel().catch(() => {}); throw notPdf(ct); }
  if (Number(res.headers.get("Content-Length") || 0) > MAX_PDF_BYTES) { res.body?.cancel().catch(() => {}); throw tooLarge(); }
  return res;
}

// Reads the body as it streams: the %PDF- header must sit in the first KiB
// (some servers prepend junk), and the read stops at the size limit instead
// of buffering whatever an unlabelled response sends.
async function readPdf(res) {
  const ct = res.headers.get("Content-Type") || "";
  const reader = res.body.getReader();
  const chunks = [];
  let total = 0;
  let checked = false;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      chunks.push(value);
      total += value.length;
      if (total > MAX_PDF_BYTES) throw tooLarge();
      if (!checked && (total >= 1024 || done)) {
        checked = true;
        const head = new Uint8Array(await new Blob(chunks).slice(0, 1024).arrayBuffer());
        if (!String.fromCharCode(...head).includes("%PDF-")) throw notPdf(ct);
      }
    }
  } catch (err) {
    reader.cancel().catch(() => {});
    throw err;
  }
  const blob = new Blob(chunks, { type: "application/pdf" });
  if (!checked) {
    const head = new Uint8Array(await blob.slice(0, 1024).arrayBuffer());
    if (!String.fromCharCode(...head).includes("%PDF-")) throw notPdf(ct);
  }
  return blob;
}

// Runs `work(signal)` under the download timeout.
async function withTimeout(work) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), FETCH_TIMEOUT_MS);
  try {
    return await work(controller.signal);
  } catch (err) {
    if (err.name === "AbortError") throw new Error("Download timed out. Check your connection and try again.");
    throw err;
  } finally {
    clearTimeout(timer);
  }
}

function filenameFromUrl(rawUrl) {
  try {
    const u = new URL(rawUrl);
    let name = decodeURIComponent(u.pathname.split("/").filter(Boolean).pop() || "document");
    name = name.replace(/[\\/:*?"<>|\u0000-\u001f]/g, "_").slice(0, 200);
    if (!/\.pdf$/i.test(name)) name += ".pdf";
    return name;
  } catch {
    return "document.pdf";
  }
}

// ---- library API -----------------------------------------------------------

async function listCollections() {
  const { res, data } = await api("/api/user/collections");
  if (res.status === 401 || res.status === 403) throw authExpired();
  if (!res.ok) throw new Error(`Failed to load collections: HTTP ${res.status}`);
  return data;
}

async function createCollection(name, parentId = "") {
  const { res, data } = await api("/api/user/collections", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ name, parent_id: parentId }),
  });
  if (res.status === 401 || res.status === 403) throw authExpired();
  if (!res.ok) throw new Error(data.error || `Failed to create collection: HTTP ${res.status}`);
  return data;
}

// Asks the library which existing collection the page's paper belongs in.
// Best-effort: a key minted before the suggest scope existed gets 403, which
// here means "no suggestion", not an expired connection. The popup then lets
// the import worker choose.
async function suggestCollection({ title, url, abstract, authors, venue, year }) {
  const { serverUrl, token } = await getConfig();
  if (!serverUrl || !token) return { mode: "off", suggestion: null };
  const { res, data } = await api("/api/user/collections/suggest", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ title, url, abstract, authors, venue, year }),
  });
  if (!res.ok) return { mode: res.status === 403 ? "unavailable" : "error", suggestion: null };
  return data;
}

async function findBySourceURL(url) {
  const { res, data } = await api(`/api/user/documents/by-source-url?url=${encodeURIComponent(url)}`);
  if (res.status === 404) return null;
  if (res.status === 401 || res.status === 403) throw authExpired();
  if (!res.ok) throw new Error(`Could not check your library: HTTP ${res.status}`);
  return data;
}

// Where a save made without the popup's picker goes: "auto" (the library
// picks one of your own collections when the fit is clear), "last" (the
// collection last picked in the popup) or "none" (the library root).
async function quickSaveDestination() {
  const { quickSaveDestination: pref, lastCollectionId, lastCollectionName } =
    await chrome.storage.local.get(["quickSaveDestination", "lastCollectionId", "lastCollectionName"]);
  const mode = pref === "last" || pref === "none" ? pref : "auto";
  if (mode === "auto") return { auto: true };
  if (mode === "none") return {};
  return { collectionId: lastCollectionId || "", collectionName: lastCollectionName || "" };
}

// `acknowledgeShared` is sent only by the popup, after it has shown the
// shared-collection warning. `title` and `authors` are sent
// only when they come from the page's bibliographic tags, complete; otherwise
// the library infers them from the PDF.
async function uploadPdf(blob, { url, title, authors, year, collectionId, collectionName, auto, acknowledgeShared }) {
  const form = new FormData();
  form.append("file", blob, filenameFromUrl(url));
  form.append("source_url", url);
  if (title) form.append("description", String(title).slice(0, 500));
  if (authors) form.append("authors", String(authors));
  if (year) form.append("year", String(year).slice(0, 4));
  if (collectionId) form.append("collection_id", collectionId);
  else if (collectionName) form.append("collection", collectionName);
  else if (auto) form.append("collection_mode", "auto");
  if (collectionId && acknowledgeShared) form.append("acknowledge_shared", "1");

  const { res, data } = await api("/api/user/extension-import", { method: "POST", body: form });
  if (res.status === 401 || res.status === 403) throw authExpired();
  if (!res.ok) throw new Error(data.error || `Upload failed: HTTP ${res.status}`);
  return data;
}

async function findDuplicate(url) {
  const existing = await findBySourceURL(url);
  return existing?.doc_id ? { duplicate: true, duplicate_of: existing.file_name, doc_id: existing.doc_id } : null;
}

async function importPdf(request) {
  const { serverUrl, token } = await getConfig();
  if (!serverUrl || !token) throw notConfigured();
  const duplicate = await findDuplicate(request.url);
  if (duplicate) return duplicate;
  const blob = await withTimeout(async (signal) => readPdf(await openPdf(request.url, { signal })));
  return uploadPdf(blob, request);
}

// ---- web pages -------------------------------------------------------------
// A page that is not a PDF is saved as a web page: its HTML, as the reader
// sees it, goes to the library, which keeps it under its address and turns it
// into a PDF without loading anything the page references. No print dialog
// and no debugger permission: the page is read with the same one-time
// activeTab access the PDF check uses.

const MAX_PAGE_BYTES = 38 * 1024 * 1024;

// Serialises the current page. Runs in the page (activeTab). Hidden elements
// are dropped as the page shows them, scripts and embedded content are
// removed, and images the page can read (same site, or served to it with
// CORS) are inlined as data: URIs, re-encoded to JPEG when the library could
// not decode their format. Anything else is left out, never referenced.
async function capturePageInTab() {
  const MAX_IMAGES = 40;
  const MAX_IMAGE_BYTES = 5 * 1024 * 1024;
  const MAX_TOTAL_IMAGE_BYTES = 25 * 1024 * 1024;
  const MAX_MARKED = 60_000;
  const KEEP = /^image\/(png|jpe?g|gif)$/i;

  const toDataUrl = (blob) => new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(r.result);
    r.onerror = () => reject(r.error);
    r.readAsDataURL(blob);
  });
  async function reencode(blob) {
    const bmp = await createImageBitmap(blob);
    const scale = Math.min(1, 2000 / Math.max(bmp.width, bmp.height));
    const canvas = new OffscreenCanvas(Math.max(1, Math.round(bmp.width * scale)), Math.max(1, Math.round(bmp.height * scale)));
    const ctx = canvas.getContext("2d");
    ctx.fillStyle = "#fff";
    ctx.fillRect(0, 0, canvas.width, canvas.height);
    ctx.drawImage(bmp, 0, 0, canvas.width, canvas.height);
    bmp.close();
    return canvas.convertToBlob({ type: "image/jpeg", quality: 0.85 });
  }
  async function inline(img) {
    const src = img.currentSrc || img.src;
    if (!src || !/^(https?:|data:image\/)/i.test(src)) return null;
    if (img.naturalWidth < 32 || img.naturalHeight < 32) return null;
    const res = await fetch(src, { credentials: "include", cache: "force-cache" });
    if (!res.ok) return null;
    let blob = await res.blob();
    if (!/^image\//i.test(blob.type) || /svg/i.test(blob.type)) return null;
    if (!KEEP.test(blob.type)) blob = await reencode(blob);
    if (blob.size > MAX_IMAGE_BYTES) return null;
    return { url: await toDataUrl(blob), size: blob.size };
  }

  // Mark what the reader cannot see, clone, unmark.
  const marked = [];
  const all = document.body ? document.body.getElementsByTagName("*") : [];
  if (all.length <= MAX_MARKED && typeof Element.prototype.checkVisibility === "function") {
    for (const el of all) {
      if (!el.checkVisibility()) { el.setAttribute("data-ag-hidden", ""); marked.push(el); }
    }
  }
  const clone = document.documentElement.cloneNode(true);
  for (const el of marked) el.removeAttribute("data-ag-hidden");
  const hiddenSet = new Set(marked);

  // Images first, while the clone's images still line up with the page's.
  const liveImgs = Array.from(document.images);
  const cloneImgs = Array.from(clone.querySelectorAll("img"));
  const inlined = new Map();
  let total = 0;
  let count = 0;
  for (let i = 0; i < liveImgs.length && count < MAX_IMAGES; i++) {
    const img = liveImgs[i];
    if (hiddenSet.has(img)) continue;
    try {
      const got = await inline(img);
      if (got && total + got.size <= MAX_TOTAL_IMAGE_BYTES) {
        inlined.set(cloneImgs[i], got.url);
        total += got.size;
        count++;
      }
    } catch { /* not readable from this page: left out */ }
  }
  for (const img of cloneImgs) {
    const url = inlined.get(img);
    for (const a of ["srcset", "sizes", "loading", "decoding", "data-src", "data-srcset"]) img.removeAttribute(a);
    if (url) img.setAttribute("src", url);
    else img.remove();
  }

  clone.querySelectorAll("[data-ag-hidden], script, noscript, style, link, iframe, frame, object, embed, template, base, source, video, audio, canvas")
    .forEach((el) => el.remove());
  // Event handlers and inline styles are noise to a reader of the text.
  for (const el of clone.querySelectorAll("*")) {
    for (const a of Array.from(el.attributes)) {
      if (/^on/i.test(a.name)) el.removeAttribute(a.name);
    }
  }
  const head = clone.querySelector("head") || clone.insertBefore(document.createElement("head"), clone.firstChild);
  const charset = document.createElement("meta");
  charset.setAttribute("charset", "utf-8");
  head.prepend(charset);

  let html = "<!doctype html>\n" + clone.outerHTML;
  if (html.length > 38 * 1024 * 1024) {
    clone.querySelectorAll("img").forEach((el) => el.remove());
    html = "<!doctype html>\n" + clone.outerHTML;
  }
  return { html, images: count };
}

async function capturePage(tabId) {
  let res;
  try {
    [res] = await chrome.scripting.executeScript({ target: { tabId }, func: capturePageInTab });
  } catch {
    throw codedError("CAPTURE_FAILED", "The browser doesn't let extensions read this page.");
  }
  const out = res?.result;
  if (!out?.html) throw codedError("CAPTURE_FAILED", "Couldn't read this page.");
  const blob = new Blob([out.html], { type: "text/html" });
  if (blob.size > MAX_PAGE_BYTES) throw new Error("This page is too large to save.");
  return blob;
}

// Saves the page in `request.tabId` as a web page. `request` carries the
// tab's address and what its tags say about it (title, authors, site,
// published), and the destination like a PDF save.
async function importPage(request) {
  const { serverUrl, token } = await getConfig();
  if (!serverUrl || !token) throw notConfigured();
  // No precheck by address: the library attaches the capture to a web page
  // already saved there without a copy, and reports any other as a duplicate.
  const blob = await capturePage(request.tabId);
  const form = new FormData();
  form.append("kind", "web_page");
  form.append("file", blob, "page.html");
  form.append("source_url", request.url);
  if (request.title) form.append("description", String(request.title).slice(0, 500));
  if (request.authors) form.append("authors", String(request.authors).slice(0, 1000));
  if (request.site) form.append("site", String(request.site).slice(0, 300));
  if (request.published) form.append("published", String(request.published).slice(0, 40));
  if (request.collectionId) form.append("collection_id", request.collectionId);
  else if (request.collectionName) form.append("collection", request.collectionName);
  else if (request.auto) form.append("collection_mode", "auto");
  if (request.collectionId && request.acknowledgeShared) form.append("acknowledge_shared", "1");
  const { res, data } = await api("/api/user/extension-import", { method: "POST", body: form });
  if (res.status === 401 || res.status === 403) throw authExpired();
  if (!res.ok) throw new Error(data.error || `Save failed: HTTP ${res.status}`);
  return data;
}

// ---- save status on the toolbar icon --------------------------------------
// A save started from the shortcut or the link menu has no popup to report
// to, so its progress and result show on the toolbar icon: a badge, and the
// icon's tooltip for the detail. (No notifications permission is needed.)
const BADGES = {
  busy: { text: "…", color: "#78716c" },
  ok: { text: "✓", color: "#16a34a" },
  error: { text: "!", color: "#dc2626" },
  action: { text: "!", color: "#d97706" },
};
const DEFAULT_TITLE = "Save to Amberglow";
let badgeTimer = null;

// `kind` is a BADGES key, or null to clear. A result clears itself after a
// while; "busy" and "action" stay until replaced.
function showStatus(kind, detail = "") {
  clearTimeout(badgeTimer);
  const badge = BADGES[kind];
  chrome.action.setBadgeText({ text: badge ? badge.text : "" }).catch(() => {});
  if (badge) chrome.action.setBadgeBackgroundColor({ color: badge.color }).catch(() => {});
  chrome.action.setTitle({ title: detail ? `Amberglow: ${detail}` : DEFAULT_TITLE }).catch(() => {});
  if (kind === "ok" || kind === "error") badgeTimer = setTimeout(() => showStatus(null), kind === "ok" ? 8_000 : 20_000);
}

async function importWithStatus(request) {
  showStatus("busy", "saving…");
  try {
    const data = request.page ? await importPage(request) : await importPdf(request);
    showStatus("ok", data.duplicate ? `already in your library${data.duplicate_of ? ` (${data.duplicate_of})` : ""}` : "saved");
    return data;
  } catch (err) {
    showStatus(err.code === "AUTH_REQUIRED" || err.code === "NOT_CONFIGURED" ? "action" : "error", `save failed: ${err.message || err}`);
    throw err;
  }
}

// Reads what the popup and the shortcut need from the page in one injection:
// whether the document itself is a PDF, the PDF a landing page points at, and
// the bibliographic meta tags used for the collection suggestion. Runs only on
// a tab the user has just invoked the extension on (activeTab). Makes no
// network request. Returns { injected: false } where scripting is refused
// (browser PDF viewers in some browsers, store pages).
async function inspectTab(tabId) {
  try {
    const [res] = await chrome.scripting.executeScript({
      target: { tabId },
      func: () => {
        const meta = (...names) => {
          for (const n of names) {
            const el = document.querySelector(`meta[name="${n}" i], meta[property="${n}" i]`);
            if (el?.content) return el.content.trim();
          }
          return "";
        };
        const authorList = Array.from(document.querySelectorAll('meta[name="citation_author" i]'))
          .map((m) => m.content.trim()).filter(Boolean);
        let pdfUrl = meta("citation_pdf_url");
        try { pdfUrl = pdfUrl ? new URL(pdfUrl, location.href).href : ""; } catch { pdfUrl = ""; }
        return {
          isPdf: document.contentType === "application/pdf",
          pdfUrl,
          // For the collection suggestion and the popup header.
          title: meta("citation_title", "dc.title", "og:title"),
          // Stored with the paper: bibliographic tags only, never og:title
          // or the tab title, which would stop the library inferring it.
          citationTitle: meta("citation_title", "dc.title"),
          abstract: meta("citation_abstract", "dc.description", "og:description", "description").slice(0, 2000),
          venue: meta("citation_journal_title", "citation_conference_title"),
          year: meta("citation_publication_date", "citation_date").slice(0, 4),
          authors: authorList.slice(0, 8).join(", "),
          allAuthors: authorList.join(", "),
          // For saving the page itself, when it is not a paper's.
          page: (() => {
            const ld = [];
            for (const el of document.querySelectorAll('script[type="application/ld+json"]')) {
              try {
                const v = JSON.parse(el.textContent || "");
                const flat = Array.isArray(v) ? v : v && Array.isArray(v["@graph"]) ? v["@graph"] : [v];
                ld.push(...flat.filter((x) => x && typeof x === "object"));
              } catch { /* not JSON */ }
            }
            const article = ld.find((x) => /Article|BlogPosting|WebPage|Report/i.test(String(x["@type"] || ""))) || {};
            const names = (v) => (Array.isArray(v) ? v : v ? [v] : [])
              .map((a) => (typeof a === "string" ? a : a && typeof a.name === "string" ? a.name : ""))
              .map((n) => n.trim()).filter((n) => n && !/^https?:\/\//i.test(n));
            const ldAuthors = names(article.author);
            const metaAuthors = Array.from(document.querySelectorAll('meta[name="author" i], meta[property="article:author" i], meta[name="citation_author" i], meta[name="parsely-author" i]'))
              .map((m) => (m.content || "").trim()).filter((n) => n && !/^https?:\/\//i.test(n));
            const publisher = article.publisher && typeof article.publisher === "object" ? article.publisher.name : "";
            return {
              title: meta("citation_title", "og:title", "twitter:title") || document.title.trim(),
              authors: [...new Set(ldAuthors.length ? ldAuthors : metaAuthors)].slice(0, 20).join(", "),
              site: meta("og:site_name", "application-name") || (typeof publisher === "string" ? publisher.trim() : ""),
              published: meta("citation_publication_date", "article:published_time", "datePublished", "date", "dc.date", "dcterms.date", "pubdate")
                || String(article.datePublished || "").trim(),
            };
          })(),
        };
      },
    });
    return { injected: true, ...(res?.result || {}) };
  } catch {
    return { injected: false };
  }
}

// The URL to save for a tab: the tab itself when it shows a PDF, else the PDF
// its landing page declares, else (scripting refused) the tab URL on trust;
// the download validates the bytes either way. null means "not a PDF".
function pdfUrlForTab(tab, info) {
  if (!parseWebUrl(tab.url)) return null;
  if (!info.injected || info.isPdf) return tab.url;
  return parseWebUrl(info.pdfUrl) ? info.pdfUrl : null;
}

// A save started outside the popup. With access to the site it runs straight
// away; otherwise the popup opens on that URL so the user can grant access
// (permission prompts need a click in an extension page).
async function quickSave(url, meta = {}) {
  if (await hasSiteAccess(url)) {
    const dest = await quickSaveDestination();
    await importWithStatus({ url, title: meta.citationTitle, authors: meta.allAuthors, year: meta.year, ...dest }).catch(() => {});
    return;
  }
  await chrome.storage.session.set({ pendingSave: { url, title: meta.title || "", at: Date.now() } });
  showStatus("action", `click to allow access to ${new URL(url).hostname} and save`);
  await chrome.action.openPopup().catch(() => {});
}

async function takePendingSave() {
  const { pendingSave } = await chrome.storage.session.get("pendingSave");
  await chrome.storage.session.remove("pendingSave");
  if (pendingSave) showStatus(null);
  if (!pendingSave || Date.now() - pendingSave.at > PENDING_LINK_TTL_MS) return null;
  return pendingSave;
}

// ---- a save waiting on a site-access prompt --------------------------------
// Some browsers close the popup when the permission prompt opens, which would
// lose the save the user clicked. So the popup queues it here first, and it
// runs when access is granted: from permissions.onAdded, or when the popup
// (if still open) asks for it, whichever comes first. Both get the same run.
const QUEUE_KEY = "queuedImport";
const QUEUE_TTL_MS = 10 * 60_000;
let queueLock = Promise.resolve();
let queuedRun = null; // { url, promise } of the last run started from the queue

function serialized(fn) {
  const next = queueLock.then(fn);
  queueLock = next.catch(() => {});
  return next;
}

// Resolves to { promise } for the run of the queued save (`url`, if given,
// must match), or null when nothing is queued or its site is still closed.
function runQueuedImport(url) {
  return serialized(async () => {
    if (queuedRun && (!url || queuedRun.url === url)) return { promise: queuedRun.promise };
    const { [QUEUE_KEY]: queued } = await chrome.storage.session.get(QUEUE_KEY);
    if (!queued || Date.now() - queued.at > QUEUE_TTL_MS || (url && queued.request.url !== url)) return null;
    if (!(await hasSiteAccess(queued.request.url))) return null;
    await chrome.storage.session.remove(QUEUE_KEY);
    const promise = importWithStatus(queued.request);
    const run = { url: queued.request.url, promise };
    queuedRun = run;
    promise.catch(() => {}).finally(() => setTimeout(() => { if (queuedRun === run) queuedRun = null; }, 60_000));
    return { promise };
  });
}

// ---- event wiring ----------------------------------------------------------

chrome.runtime.onInstalled.addListener(() => {
  chrome.contextMenus.create(
    { id: "save-pdf-link", title: "Save linked PDF to Amberglow", contexts: ["link"], targetUrlPatterns: ["https://*/*"] },
    () => void chrome.runtime.lastError,
  );
  chrome.scripting.unregisterContentScripts({ ids: [LEGACY_BRIDGE_ID] }).catch(() => {});
});
chrome.permissions.onAdded.addListener(() => { runQueuedImport().catch(() => {}); });

chrome.contextMenus.onClicked.addListener((info) => {
  if (info.menuItemId !== "save-pdf-link" || !parseWebUrl(info.linkUrl)) return;
  quickSave(info.linkUrl).catch(() => {});
});

chrome.commands.onCommand.addListener(async (command, tab) => {
  if (command !== "save-current-tab") return;
  tab = tab || (await chrome.tabs.query({ active: true, currentWindow: true }))[0];
  if (!tab?.id) return;
  const info = await inspectTab(tab.id);
  const url = pdfUrlForTab(tab, info);
  if (!url) {
    // Not a paper: save the page itself. The shortcut granted activeTab.
    if (info.isPdf) {
      // An http:// PDF: the viewer around it is not a page to save.
      showStatus("error", "only HTTPS PDFs can be saved");
      return;
    }
    if (!info.injected || !/^https?:/i.test(tab.url || "")) {
      showStatus("error", "this page can't be saved");
      return;
    }
    const dest = await quickSaveDestination();
    importWithStatus({ page: true, tabId: tab.id, url: tab.url, ...info.page, ...dest }).catch(() => {});
    return;
  }
  // The tab title is for the popup's header only (a pending save), never stored.
  quickSave(url, { ...info, title: info.title || tab.title }).catch(() => {});
});

// Extension pages (the popup, and options, which opens in a tab) carry the
// extension's own URL; content scripts carry the web page's.
const fromExtensionPage = (sender) => sender.id === chrome.runtime.id &&
  (sender.url || "").startsWith(chrome.runtime.getURL(""));

async function handleMessage(msg, sender) {
  if (!fromExtensionPage(sender)) return { ok: false, error: "forbidden" };
  switch (msg?.type) {
    case "list-collections":
      return { ok: true, data: await listCollections() };
    case "create-collection":
      return { ok: true, data: await createCollection(msg.name, msg.parentId) };
    case "suggest-collection":
      try { return { ok: true, data: await suggestCollection(msg) }; } catch { return { ok: true, data: { mode: "error", suggestion: null } }; }
    case "inspect-tab": {
      const tab = await chrome.tabs.get(msg.tabId);
      const info = await inspectTab(tab.id);
      return { ok: true, info, url: pdfUrlForTab(tab, info) };
    }
    case "import-page": {
      // The popup saves the page in its own tab; the address is the tab's,
      // read here rather than taken from the message.
      const tab = await chrome.tabs.get(msg.tabId);
      if (!/^https?:/i.test(tab.url || "")) return { ok: false, error: "Only web pages can be saved." };
      const { type, ...request } = msg;
      const data = await importWithStatus({ ...request, page: true, tabId: tab.id, url: tab.url });
      return { ok: true, duplicate: !!data.duplicate, duplicate_of: data.duplicate_of || null, doc_id: data.doc_id || null };
    }
    case "take-pending-save":
      return { ok: true, pending: await takePendingSave() };
    case "queue-import": {
      if (!parseWebUrl(msg.url)) return { ok: false, error: "Only PDFs served over HTTPS can be saved." };
      const { type, ...request } = msg;
      await chrome.storage.session.set({ [QUEUE_KEY]: { request, at: Date.now() } });
      return { ok: true };
    }
    case "drop-queued-import":
      await chrome.storage.session.remove(QUEUE_KEY);
      return { ok: true };
    case "import":
    case "run-queued-import": {
      // The popup waits for the upload to render success/failure inline. If it
      // closes first, the toolbar badge still reports the outcome.
      let data;
      if (msg.type === "import") {
        data = await importWithStatus(msg);
      } else {
        const run = await runQueuedImport(msg.url);
        if (!run) return { ok: false, error: "Nothing is waiting to be saved. Click Save again." };
        data = await run.promise;
      }
      return { ok: true, duplicate: !!data.duplicate, duplicate_of: data.duplicate_of || null, doc_id: data.doc_id || null };
    }
    default:
      return { ok: false, error: "unknown message" };
  }
}

chrome.runtime.onMessage.addListener((msg, sender, sendResponse) => {
  handleMessage(msg, sender)
    .then(sendResponse)
    .catch((err) => sendResponse({ ok: false, code: err.code, error: err.message || String(err) }));
  return true; // async response
});
