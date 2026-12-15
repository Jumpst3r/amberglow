const $ = (id) => document.getElementById(id);

// Icons are built as DOM nodes, never parsed from HTML strings. Each call
// returns a fresh element. Children are [tag, attributes] pairs.
const SVG_NS = "http://www.w3.org/2000/svg";
const ROUND = { fill: "none", stroke: "currentColor", "stroke-linecap": "round", "stroke-linejoin": "round" };

function svg(attrs, children) {
  const el = document.createElementNS(SVG_NS, "svg");
  for (const [k, v] of Object.entries({ viewBox: "0 0 24 24", ...attrs })) el.setAttribute(k, v);
  for (const [tag, childAttrs] of children) {
    const child = document.createElementNS(SVG_NS, tag);
    for (const [k, v] of Object.entries(childAttrs)) child.setAttribute(k, v);
    el.appendChild(child);
  }
  return el;
}

const ICONS = {
  ok: () => svg({ class: "icon", width: 14, height: 14, ...ROUND, "stroke-width": 2.5 }, [
    ["polyline", { points: "20 6 9 17 4 12" }],
  ]),
  err: () => svg({ class: "icon", width: 14, height: 14, ...ROUND, "stroke-width": 2.5 }, [
    ["circle", { cx: 12, cy: 12, r: 10 }],
    ["line", { x1: 15, y1: 9, x2: 9, y2: 15 }],
    ["line", { x1: 9, y1: 9, x2: 15, y2: 15 }],
  ]),
  info: () => svg({ class: "icon", width: 14, height: 14, ...ROUND, "stroke-width": 2.5 }, [
    ["circle", { cx: 12, cy: 12, r: 10 }],
    ["line", { x1: 12, y1: 16, x2: 12, y2: 12 }],
    ["line", { x1: 12, y1: 8, x2: 12.01, y2: 8 }],
  ]),
};

const plusIcon = () => svg({ width: 11, height: 11, fill: "none", stroke: "currentColor", "stroke-width": 2.5, "stroke-linecap": "round", "aria-hidden": "true" }, [
  ["line", { x1: 12, y1: 5, x2: 12, y2: 19 }],
  ["line", { x1: 5, y1: 12, x2: 19, y2: 12 }],
]);
const confirmIcon = () => svg({ width: 12, height: 12, ...ROUND, "stroke-width": 2.5, "aria-hidden": "true" }, [
  ["polyline", { points: "20 6 9 17 4 12" }],
]);
const cancelIcon = () => svg({ width: 12, height: 12, ...ROUND, "stroke-width": 2.5, "aria-hidden": "true" }, [
  ["line", { x1: 18, y1: 6, x2: 6, y2: 18 }],
  ["line", { x1: 6, y1: 6, x2: 18, y2: 18 }],
]);
const checkIcon = () => svg({ class: "collection-row__check", width: 14, height: 14, fill: "none", "aria-hidden": "true" }, [
  ["path", { d: "m5 12 4 4L19 6", stroke: "currentColor", "stroke-width": 2.5, "stroke-linecap": "round", "stroke-linejoin": "round" }],
]);
const chevronIcon = () => svg({ class: "collection-row__chevron", width: 14, height: 14, ...ROUND, "stroke-width": 2, "aria-hidden": "true" }, [
  ["path", { d: "m6 9 6 6 6-6" }],
]);
const rootIcon = () => svg({ class: "collection-root__icon", width: 14, height: 14, ...ROUND, "stroke-width": 1.8, "aria-hidden": "true" }, [
  ["path", { d: "M4 4h16v16H4z" }],
  ["path", { d: "M8 8h8M8 12h8M8 16h5" }],
]);

// An icon followed by a text label, e.g. inside the status line or the save button.
function iconLabel(el, icon, text, labelAttrs = {}) {
  const label = document.createElement("span");
  for (const [k, v] of Object.entries(labelAttrs)) label.setAttribute(k, v);
  label.textContent = text;
  el.replaceChildren(...(icon ? [icon] : []), label);
}

// Matches frontend/src/lib/collectionColors.ts
const COLLECTION_COLORS = [
  { light: "#3b5b8c", dark: "#9db5d9", lightMuted: "rgba(59,91,140,0.1)", darkMuted: "rgba(157,181,217,0.14)" },
  { light: "#9a4a23", dark: "#e0a07c", lightMuted: "rgba(154,74,35,0.1)", darkMuted: "rgba(224,160,124,0.14)" },
  { light: "#5c6421", dark: "#bfc78a", lightMuted: "rgba(92,100,33,0.1)", darkMuted: "rgba(191,199,138,0.14)" },
  { light: "#7a3e6f", dark: "#d6a3cc", lightMuted: "rgba(122,62,111,0.1)", darkMuted: "rgba(214,163,204,0.14)" },
  { light: "#2f6271", dark: "#8fc0cc", lightMuted: "rgba(47,98,113,0.1)", darkMuted: "rgba(143,192,204,0.14)" },
  { light: "#6f5130", dark: "#cdb18f", lightMuted: "rgba(111,81,48,0.1)", darkMuted: "rgba(205,177,143,0.14)" },
  { light: "#4b5563", dark: "#a8b0bd", lightMuted: "rgba(75,85,99,0.1)", darkMuted: "rgba(168,176,189,0.14)" },
  { light: "#6b5876", dark: "#bfaecb", lightMuted: "rgba(107,88,118,0.1)", darkMuted: "rgba(191,174,203,0.14)" },
];

function getCollectionColor(name, allNames) {
  const dark = document.documentElement.dataset.theme === "dark";
  const sorted = [...allNames].filter((c) => c && c !== "__uncategorized").sort();
  const idx = sorted.indexOf(name);
  const entry = COLLECTION_COLORS[(idx >= 0 ? idx : 0) % COLLECTION_COLORS.length];
  return { solid: dark ? entry.dark : entry.light, muted: dark ? entry.darkMuted : entry.lightMuted };
}

// shared/ownerName are set only when the reader chose a suggested collection
// that belongs to someone else, after seeing the warning.
let selected = { id: "", name: "" };
// Default destination ("auto" | "last" | "none"), from the options page.
let destinationPref = "auto";
// True once the reader has clicked a destination; a suggestion arriving
// afterwards never overrides it.
let userPicked = false;
// The library's suggestion for this page: { id, path, shared, owner_name,
// preselect }. Only the destination: the library gives no reasons, and the
// popup shows none.
let suggestion = null;
// Loaded collections, mutated in place when the user creates a new one so the
// pills can re-render without another round-trip to list-collections.
let collectionsData = { details: [], names: [] };
let creatingCollection = false;
let activeTab = null;
// Saving the page itself (a web page), not a PDF: { tabId, title, authors,
// site, published } from the page's tags, or null.
let pageMode = null;
let collectionFilter = "";
const collapsedCollections = new Set();

async function loadPrefs() {
  const { lastCollectionId, lastCollectionName, quickSaveDestination } =
    await chrome.storage.local.get(["lastCollectionId", "lastCollectionName", "quickSaveDestination"]);
  destinationPref = quickSaveDestination === "last" || quickSaveDestination === "none" ? quickSaveDestination : "auto";
  if (destinationPref === "last" && (lastCollectionId !== undefined || lastCollectionName !== undefined)) {
    selected = { id: lastCollectionId || "", name: lastCollectionName || "" };
  }
}

// Saving to the root without having picked it, under the Auto default,
// hands the choice to the import worker.
function wantsWorkerAuto() {
  return destinationPref === "auto" && !userPicked && !selected.id && !selected.name;
}

function savePrefs() {
  chrome.storage.local.set({
    lastCollectionId: selected.id,
    lastCollectionName: selected.name,
  });
}

function updateSaveLabel() {
  const label = $("save-label");
  if (!label || $("save").disabled) return;
  const what = pageMode ? "Save page" : "Save";
  let text = selected.name ? `${what} to ${selected.name.replaceAll("/", " › ")}` : `${what} to library`;
  if (selected.shared) text += " (shared)";
  label.textContent = text;
  $("save").title = text;
  const warn = $("shared-warning");
  if (warn) {
    warn.style.display = selected.shared ? "flex" : "none";
    if (selected.shared) {
      warn.lastElementChild.textContent = `This collection is shared${selected.ownerName ? ` by ${selected.ownerName}` : ""}. Everyone with access to it will be able to open this ${pageMode ? "page" : "PDF"}.`;
    }
  }
}

function setStatus(kind, msg) {
  const el = $("status");
  if (!kind) { el.replaceChildren(); el.className = ""; return; }
  el.className = `status ${kind}`;
  iconLabel(el, ICONS[kind]?.(), msg);
}

function showView(id) {
  ["view-empty", "view-reconnect", "view-checking", "view-not-pdf", "view-ready"].forEach((v) => {
    $(v).style.display = v === id ? "block" : "none";
  });
  const target = $(id).querySelector("button, [href], input");
  if (target) setTimeout(() => target.focus(), 0);
}

function collectionLabel(path) {
  return path.split("/").at(-1) || path;
}

function compareCollectionPaths(left, right) {
  const a = left.split("/");
  const b = right.split("/");
  for (let i = 0; i < Math.min(a.length, b.length); i += 1) {
    const comparison = a[i].localeCompare(b[i]);
    if (comparison) return comparison;
  }
  return a.length - b.length;
}

function collectionNodes() {
  const byPath = new Map();
  collectionsData.details.forEach((detail) => {
    if (detail?.name) byPath.set(detail.name, { ...detail, label: detail.label || collectionLabel(detail.name) });
  });
  collectionsData.names.forEach((name) => {
    if (name && !byPath.has(name)) byPath.set(name, { id: "", name, label: collectionLabel(name), parent_id: "" });
  });
  // A legacy response may list a deeply nested path without an empty parent.
  // Add those visual ancestors so the hierarchy never appears to skip a level.
  [...byPath.keys()].forEach((path) => {
    const parts = path.split("/");
    for (let i = 1; i < parts.length; i += 1) {
      const ancestor = parts.slice(0, i).join("/");
      if (!byPath.has(ancestor)) byPath.set(ancestor, { id: "", name: ancestor, label: collectionLabel(ancestor), parent_id: "" });
    }
  });
  return [...byPath.values()]
    .map((node) => ({ ...node, path: node.name, parentPath: node.name.includes("/") ? node.name.slice(0, node.name.lastIndexOf("/")) : "" }))
    .sort((a, b) => compareCollectionPaths(a.path, b.path));
}

function selectCollection(node, focusPath = node.name) {
  selected = { id: node.id || "", name: node.name || "" };
  userPicked = true;
  savePrefs();
  renderCollectionPicker();
  updateSaveLabel();
  if (focusPath) setTimeout(() => document.querySelector(`[data-collection-path="${CSS.escape(focusPath)}"]`)?.focus(), 0);
}

function renderCollectionPicker() {
  const tree = $("collection-tree");
  const createSlot = $("collection-create-slot");
  const nodes = collectionNodes();
  const filter = $("collection-filter");
  const query = collectionFilter.trim().toLocaleLowerCase();
  filter.style.display = nodes.length > 6 ? "block" : "none";
  tree.replaceChildren();
  createSlot.replaceChildren();

  const root = document.createElement("button");
  const rootActive = !selected.name;
  root.type = "button";
  root.className = `collection-root${rootActive ? " collection-root--selected" : ""}`;
  root.setAttribute("role", "treeitem");
  root.setAttribute("aria-selected", String(rootActive));
  root.replaceChildren(rootIcon());
  root.appendChild(document.createTextNode("Library root"));
  if (rootActive) root.appendChild(checkIcon());
  root.addEventListener("click", () => selectCollection({ id: "", name: "" }, ""));
  tree.appendChild(root);

  if (!nodes.length) {
    const empty = document.createElement("div");
    empty.className = "collections-empty";
    empty.textContent = "No collections yet. Your paper will be saved in the library root.";
    tree.appendChild(empty);
  } else {
    const visible = new Set();
    nodes.forEach((node) => {
      if (query && !node.label.toLocaleLowerCase().includes(query)) return;
      visible.add(node.path);
      let parent = node.parentPath;
      while (parent) {
        visible.add(parent);
        parent = parent.includes("/") ? parent.slice(0, parent.lastIndexOf("/")) : "";
      }
    });
    const children = new Map();
    nodes.forEach((node) => {
      const list = children.get(node.parentPath) || [];
      list.push(node);
      children.set(node.parentPath, list);
    });
    const renderBranch = (parentPath, depth) => {
      (children.get(parentPath) || []).forEach((node) => {
        if (query && !visible.has(node.path)) return;
        const descendants = children.get(node.path) || [];
        const expanded = query || !collapsedCollections.has(node.path);
        const active = selected.id === (node.id || "") && selected.name === node.name;
        const row = document.createElement("div");
        row.className = `collection-row${active ? " collection-row--selected" : ""}`;
        row.style.paddingLeft = `${depth * 14 + 3}px`;
        row.setAttribute("role", "none");

        if (descendants.length) {
          const toggle = document.createElement("button");
          toggle.type = "button";
          toggle.className = "collection-row__toggle";
          toggle.setAttribute("aria-label", `${expanded ? "Collapse" : "Expand"} ${node.label}`);
          toggle.setAttribute("aria-expanded", String(expanded));
          toggle.replaceChildren(chevronIcon());
          toggle.addEventListener("click", () => {
            if (collapsedCollections.has(node.path)) collapsedCollections.delete(node.path);
            else collapsedCollections.add(node.path);
            renderCollectionPicker();
          });
          row.appendChild(toggle);
        } else {
          const spacer = document.createElement("span");
          spacer.className = "collection-row__spacer";
          row.appendChild(spacer);
        }

        const target = document.createElement("button");
        target.type = "button";
        target.className = "collection-row__target";
        target.dataset.collectionPath = node.path;
        target.setAttribute("role", "treeitem");
        target.setAttribute("aria-level", String(depth + 1));
        target.setAttribute("aria-selected", String(active));
        target.title = node.path;
        const color = getCollectionColor(node.path, nodes.map((item) => item.path));
        const dot = document.createElement("span");
        dot.className = "collection-row__dot";
        dot.style.background = color.solid;
        target.appendChild(dot);
        const label = document.createElement("span");
        label.className = "collection-row__name";
        label.textContent = node.label;
        target.appendChild(label);
        if (suggestion && !suggestion.shared && suggestion.id && suggestion.id === node.id) {
          const badge = document.createElement("span");
          badge.className = "collection-row__suggested";
          badge.textContent = "Suggested";
          target.appendChild(badge);
        }
        // Selection is drawn in ink, as in the app and the Word add-in; the
        // dot alone carries the collection's colour.
        if (active) target.appendChild(checkIcon());
        target.addEventListener("click", () => selectCollection(node));
        row.appendChild(target);
        tree.appendChild(row);
        if (expanded) renderBranch(node.path, depth + 1);
      });
    };
    renderBranch("", 0);
    if (query && visible.size === 0) {
      const noMatch = document.createElement("div");
      noMatch.className = "collections-no-match";
      noMatch.textContent = `No collections match “${collectionFilter}”.`;
      tree.appendChild(noMatch);
    }
  }

  renderSharedSuggestion();

  if (creatingCollection) {
    createSlot.appendChild(buildCreateForm());
  } else {
    const newButton = document.createElement("button");
    // Never offer to nest inside a shared collection: it is not in this tree.
    const canNest = Boolean(selected.id && selected.name && !selected.shared);
    newButton.type = "button";
    newButton.className = "collection-new";
    newButton.replaceChildren(plusIcon());
    newButton.appendChild(document.createTextNode(canNest ? "New sub-collection" : "New collection"));
    if (canNest) {
      const hint = document.createElement("span");
      hint.className = "collection-new__hint";
      hint.textContent = `inside ${selected.name.replaceAll("/", " › ")}`;
      newButton.appendChild(hint);
    }
    newButton.addEventListener("click", () => { creatingCollection = true; renderCollectionPicker(); });
    createSlot.appendChild(newButton);
  }
}

// A suggestion that points at someone else's shared collection is never
// pre-selected. It is offered as a card that says who will see the PDF, and
// only an explicit click makes it the destination.
function renderSharedSuggestion() {
  const slot = $("suggestion-slot");
  if (!slot) return;
  slot.replaceChildren();
  if (!suggestion || !suggestion.shared || !suggestion.preselect) return;
  const chosen = selected.shared && selected.id === suggestion.id;
  const card = document.createElement("div");
  card.className = `suggest-card${chosen ? " suggest-card--chosen" : ""}`;
  const text = document.createElement("p");
  text.className = "suggest-card__text";
  const strong = document.createElement("strong");
  strong.textContent = suggestion.path.replaceAll("/", " › ");
  text.append("Best fit: ", strong,
    suggestion.owner_name ? `, shared by ${suggestion.owner_name}. ` : ", a shared collection. ",
    "Everyone with access to it will be able to open this PDF.");
  card.appendChild(text);
  const btn = document.createElement("button");
  btn.type = "button";
  btn.className = "suggest-card__btn";
  btn.textContent = chosen ? "Selected" : "Save there instead";
  btn.disabled = chosen;
  btn.addEventListener("click", () => {
    // Not remembered as the last destination: a quick-save cannot show this
    // warning, so it must never reuse a shared collection.
    selected = { id: suggestion.id, name: suggestion.path, shared: true, ownerName: suggestion.owner_name || "" };
    userPicked = true;
    renderCollectionPicker();
    updateSaveLabel();
  });
  card.appendChild(btn);
  slot.appendChild(card);
}

function requestSuggestion(page, fallbackTitle, importUrl) {
  chrome.runtime.sendMessage({
    type: "suggest-collection",
    title: page.title || fallbackTitle || "",
    abstract: page.abstract || "",
    authors: page.authors || "",
    venue: page.venue || "",
    year: page.year || "",
    url: importUrl,
  }, (resp) => {
    if (chrome.runtime.lastError) return;
    const s = resp?.ok ? resp.data?.suggestion : null;
    if (!s || !s.id) return;
    suggestion = s;
    if (destinationPref === "auto" && !userPicked && s.preselect && !s.shared) {
      const known = collectionsData.details.some((d) => d.id === s.id);
      if (known) selected = { id: s.id, name: s.path };
    }
    renderCollectionPicker();
    updateSaveLabel();
  });
}

// Creates a top-level collection, or a child of the selected destination when
// that destination has an API id. The resulting child is selected immediately.
function buildCreateForm() {
  const form = document.createElement("form");
  form.className = "collection-create";

  const input = document.createElement("input");
  input.type = "text";
  input.className = "collection-create__input";
  const parent = selected.id && selected.name ? selected : null;
  input.placeholder = parent ? `New collection in ${parent.name.replaceAll("/", " › ")}…` : "Collection name…";
  input.maxLength = 100;
  input.setAttribute("aria-label", "New collection name");

  const confirm = document.createElement("button");
  confirm.type = "submit";
  confirm.className = "collection-create__btn collection-create__confirm";
  confirm.title = "Create";
  confirm.replaceChildren(confirmIcon());

  const cancel = document.createElement("button");
  cancel.type = "button";
  cancel.className = "collection-create__btn collection-create__cancel";
  cancel.title = "Cancel";
  cancel.replaceChildren(cancelIcon());
  cancel.addEventListener("click", () => { creatingCollection = false; renderCollectionPicker(); });

  const err = document.createElement("div");
  err.className = "collection-create__error";

  const selectExisting = (id, name) => {
    creatingCollection = false;
    selectCollection({ id, name });
  };

  const submit = () => {
    const name = input.value.trim();
    if (!name) return;
    if (name.startsWith("__")) { err.textContent = "That name is reserved."; return; }
    const fullName = parent ? `${parent.name}/${name}` : name;
    const existing = collectionsData.details.find((d) => d.name === fullName);
    if (existing) { selectExisting(existing.id, existing.name); return; }
    if (collectionsData.names.includes(fullName)) { selectExisting("", fullName); return; }

    confirm.disabled = true;
    cancel.disabled = true;
    input.disabled = true;
    err.textContent = "";
    chrome.runtime.sendMessage({ type: "create-collection", name, parentId: parent?.id || "" }, (resp) => {
      if (chrome.runtime.lastError || !resp || !resp.ok) {
        err.textContent = resp?.error || "Couldn't create collection.";
        confirm.disabled = false;
        cancel.disabled = false;
        input.disabled = false;
        input.focus();
        return;
      }
      const data = resp.data || {};
      const created = { id: data.id || "", name: data.name || fullName, label: data.label || name, parent_id: data.parent_id || parent?.id || "" };
      if (!collectionsData.details.some((d) => d.name === created.name)) {
        collectionsData.details.push(created);
      }
      selectExisting(created.id, created.name);
    });
  };

  form.addEventListener("submit", (e) => { e.preventDefault(); submit(); });
  input.addEventListener("keydown", (e) => {
    if (e.key === "Escape") { e.preventDefault(); creatingCollection = false; renderCollectionPicker(); }
  });

  form.appendChild(input);
  form.appendChild(confirm);
  form.appendChild(cancel);
  form.appendChild(err);
  // Focus once the node is in the DOM.
  setTimeout(() => input.focus(), 0);
  return form;
}

function renderResultActions({ canRetry }) {
  const row = $("result-actions");
  row.replaceChildren();
  row.style.display = "flex";

  if (canRetry) {
    const retry = document.createElement("button");
    retry.type = "button";
    retry.className = "result-action";
    retry.textContent = "Try again";
    retry.addEventListener("click", () => {
      $("result-actions").style.display = "none";
      $("result-actions").replaceChildren();
      onSaveClick();
    });
    row.appendChild(retry);
  }
}

async function applyTheme() {
  const { theme } = await chrome.storage.local.get(["theme"]);
  document.documentElement.dataset.theme = theme === "dark" ? "dark" : "light";
}

$("open-options").addEventListener("click", () => chrome.runtime.openOptionsPage());
$("empty-open-options").addEventListener("click", () => chrome.runtime.openOptionsPage());
$("reconnect-open-options").addEventListener("click", () => chrome.runtime.openOptionsPage());
$("collection-filter").addEventListener("input", (event) => {
  collectionFilter = event.target.value.trim().toLocaleLowerCase();
  renderCollectionPicker();
});

const send = (msg) => new Promise((resolve) => {
  chrome.runtime.sendMessage(msg, (resp) => resolve(chrome.runtime.lastError ? null : resp));
});

function hostOf(raw) {
  try { return new URL(raw).hostname; } catch { return ""; }
}

function fileNameOf(raw) {
  try { return decodeURIComponent(new URL(raw).pathname.split("/").filter(Boolean).pop() || raw); } catch { return raw; }
}

async function init() {
  const { serverUrl, token } = await chrome.storage.local.get(["serverUrl", "token"]);
  if (!serverUrl || !token) {
    showView("view-empty");
    return;
  }

  // A link-menu or shortcut save that needs site access first hands its URL
  // to the popup, which can ask for that access.
  const pending = (await send({ type: "take-pending-save" }))?.pending;
  if (pending?.url) {
    showReady({ title: pending.title || fileNameOf(pending.url), url: pending.url }, pending.url, {});
    return;
  }

  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  if (!tab?.id || !/^https?:/i.test(tab.url || "")) {
    showView("view-not-pdf");
    return;
  }
  showView("view-checking");
  const resp = await send({ type: "inspect-tab", tabId: tab.id });
  if (resp?.ok && resp.url && sitePattern(tab.url)) {
    showReady(tab, resp.url, resp.info || {});
  } else if (resp?.ok && resp.info?.isPdf) {
    // A PDF the extension won't download (it only fetches over HTTPS): never
    // save the browser's PDF viewer as if it were a web page.
    $("not-pdf-title").textContent = "Only HTTPS pages can be saved";
    $("not-pdf-text").textContent = "This PDF isn't served over HTTPS, so the extension won't download it. Download the PDF and upload it to your library instead.";
    showView("view-not-pdf");
  } else if (resp?.ok && resp.info?.injected) {
    // Not a paper: the page itself is saved, as a web page.
    showPageReady(tab, resp.info.page || {});
  } else {
    showView("view-not-pdf");
  }
}

// The ready view for saving the page the reader is on. It needs no site
// access: the page is read once, through the click that opened the popup.
function showPageReady(tab, page) {
  pageMode = {
    tabId: tab.id,
    title: page.title || tab.title || "",
    authors: page.authors || "",
    site: page.site || "",
    published: page.published || "",
  };
  showReady({ ...tab, title: pageMode.title }, tab.url, { title: pageMode.title });
}

// Whether the save must first ask for access to the PDF's site, and the
// pattern to ask for. Set by showReady.
let access = { needed: false, pattern: "" };

async function showReady(tab, importUrl, page) {
  showView("view-ready");
  activeTab = { ...tab, importUrl };
  $("document-title").textContent = page.title || tab.title || importUrl;
  const host = hostOf(importUrl);
  $("document-host").textContent = pageMode
    ? `${pageMode.site || host} · Web page${pageMode.published ? ` · ${pageMode.published.slice(0, 10)}` : ""}`
    : importUrl !== tab.url ? `${host} · PDF linked from this page` : host;
  // Remote favicons are not loaded: that would be a request the user did not ask for.
  $("document-favicon").src = (tab.url === importUrl && /^data:image\//.test(tab.favIconUrl || "")) ? tab.favIconUrl : "icons/icon16.png";

  const pattern = sitePattern(importUrl);
  const granted = pageMode || (pattern ? await chrome.permissions.contains({ origins: [pattern] }).catch(() => false) : false);
  access = { needed: !granted, pattern };
  const note = $("access-note");
  note.style.display = access.needed ? "flex" : "none";
  if (access.needed) {
    iconLabel(note, ICONS.info(), `To download this PDF, the extension needs access to ${host}. Your browser will ask once when you save.`);
  }

  loadPrefs().then(() => {
    if (destinationPref === "auto") requestSuggestion(page, tab.title, importUrl);
    chrome.runtime.sendMessage({ type: "list-collections" }, (resp) => {
      if (chrome.runtime.lastError) resp = null;
      if (!resp || !resp.ok) {
        collectionsData = { details: [], names: [] };
        renderCollectionPicker();
        if (resp?.code === "AUTH_REQUIRED") {
          showView("view-reconnect");
        } else {
          $("save").disabled = false;
          setStatus("err", resp?.error || "Couldn't load your collections.");
        }
        return;
      }
      const data = resp.data || {};
      const details = Array.isArray(data.collection_details) ? data.collection_details : [];
      const names = Array.isArray(data.collections) ? data.collections : [];
      collectionsData = { details, names };

      const allIds = new Set(details.map((c) => c.id));
      // A suggestion that arrived before the collection list is applied now.
      if (suggestion && !suggestion.shared && suggestion.preselect && destinationPref === "auto" && !userPicked && allIds.has(suggestion.id)) {
        selected = { id: suggestion.id, name: suggestion.path };
      }
      if (selected.shared) {
        // A shared suggestion the reader chose is not in their own tree.
      } else if (selected.id && !allIds.has(selected.id)) {
        selected = { id: "", name: "" };
      } else if (selected.name && !selected.id) {
        // Older popup versions saved the path but not always the id. Resolve it
        // before drawing so the selected row and the import use the same,
        // unambiguous collection identity.
        const matchingDetail = details.find((detail) => detail.name === selected.name);
        if (matchingDetail) selected = { id: matchingDetail.id, name: matchingDetail.name };
        else if (!names.includes(selected.name)) selected = { id: "", name: "" };
      }

      renderCollectionPicker();
      $("save").disabled = false;
      updateSaveLabel();
    });
  });

  $("save").addEventListener("click", onSaveClick);
}

// The permission request must be the first thing the click does: browsers
// accept it only while handling the user's gesture. The save is queued in the
// background at the same time, because some browsers close the popup when the
// prompt opens; the background then saves as soon as access is granted.
function onSaveClick() {
  if (!access.needed) { runImport(); return; }
  const asking = chrome.permissions.request({ origins: [access.pattern] });
  chrome.runtime.sendMessage({ type: "queue-import", ...importRequest() }, () => void chrome.runtime.lastError);
  asking.then((granted) => {
    if (!granted) {
      chrome.runtime.sendMessage({ type: "drop-queued-import" }, () => void chrome.runtime.lastError);
      setStatus("err", `Saving needs access to ${hostOf(activeTab.importUrl)}. Nothing was downloaded.`);
      return;
    }
    access.needed = false;
    $("access-note").style.display = "none";
    runImport({ queued: true });
  }).catch((err) => setStatus("err", err.message || "Couldn't request access."));
}

function importRequest() {
  return {
    url: activeTab?.importUrl,
    collectionName: selected.name || "",
    collectionId: selected.id || "",
    auto: wantsWorkerAuto(),
    acknowledgeShared: !!selected.shared,
  };
}

function runImport({ queued = false } = {}) {
  if (pageMode) {
    runRequest({ type: "import-page", ...pageMode, ...importRequest(), url: undefined });
    return;
  }
  runRequest({ type: queued ? "run-queued-import" : "import", ...importRequest() });
}

function runRequest(payload) {
  const btn = $("save");
  btn.disabled = true;
  btn.classList.remove("success", "failure");
  const spinner = document.createElement("span");
  spinner.className = "spinner";
  spinner.setAttribute("aria-hidden", "true");
  iconLabel(btn, spinner, "Saving…", { id: "save-label" });
  setStatus(null);
  $("result-actions").style.display = "none";
  $("result-actions").replaceChildren();

  chrome.runtime.sendMessage(payload, (resp) => {
    if (chrome.runtime.lastError) {
      btn.classList.add("failure");
      iconLabel(btn, ICONS.err(), "Save failed");
      setStatus("err", "The extension didn't respond. Try again.");
      renderResultActions({ canRetry: true });
      btn.disabled = false;
      return;
    }
    if (resp && resp.ok) {
      btn.classList.add("success");
      iconLabel(btn, ICONS.ok(), resp.duplicate ? "Already in library" : "Saved", { class: "queued-label" });
      if (resp.duplicate) {
        setStatus(null);
      } else {
        setStatus("info", pageMode
          ? "Saved as a web page, accessed today. It'll be readable in your library shortly."
          : "It'll appear in your library shortly.");
      }
    } else {
      const lastError = resp?.error || "Save failed.";
      if (resp?.code === "AUTH_REQUIRED") {
        showView("view-reconnect");
        return;
      }
      btn.classList.add("failure");
      iconLabel(btn, ICONS.err(), "Save failed");
      setStatus("err", lastError);
      renderResultActions({ canRetry: true });
      btn.disabled = false;
    }
  });
}

applyTheme().then(init);
