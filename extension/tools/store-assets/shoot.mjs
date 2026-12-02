// Builds the Chrome Web Store images into extension/store-assets/.
//
// The popup captures are the real extension popup, loaded unpacked in
// Chromium against a mock library. The marketing frames reuse
// the landing page's screenshots (frontend/public/screenshots/home) and the
// app's DM Sans font. Run it with extension/tools/store-assets/build.sh.
import { createRequire } from "node:module";
import fs from "node:fs";
import http from "node:http";
import path from "node:path";

const { chromium } = createRequire(process.cwd() + "/")("playwright");
const REPO = "/repo";
const OUT = "/out";
const RAW = "/tmp/raw";
fs.mkdirSync(RAW, { recursive: true });

// ---- mock library + static files ------------------------------------------
const COLLECTIONS = [
  ["c1", "Computer-Vision", ""], ["c2", "Computer-Vision/Segmentation", "c1"], ["c3", "Computer-Vision/Video", "c1"],
  ["c4", "Reading-Group", ""], ["c5", "Security", ""], ["c6", "Security/Benchmarks", "c5"], ["c7", "Security/Defenses", "c5"],
];
const TYPES = { ".png": "image/png", ".webp": "image/webp", ".woff2": "font/woff2", ".svg": "image/svg+xml", ".html": "text/html" };
const pages = {};
http.createServer((req, res) => {
  const u = new URL(req.url, "http://x");
  const cors = { "Access-Control-Allow-Origin": req.headers.origin || "*", "Access-Control-Allow-Headers": "Authorization, Content-Type", "Access-Control-Allow-Methods": "GET,POST,OPTIONS" };
  const json = (body, status = 200) => { res.writeHead(status, { ...cors, "Content-Type": "application/json" }); res.end(JSON.stringify(body)); };
  if (req.method === "OPTIONS") { res.writeHead(204, cors); return res.end(); }
  if (u.pathname === "/api/user/collections") {
    return json({ collections: COLLECTIONS.map((c) => c[1]), collection_details: COLLECTIONS.map(([id, name, parent_id]) => ({ id, name, parent_id })) });
  }
  if (u.pathname === "/api/user/collections/suggest") return json({ suggestion: { id: "c2", path: "Computer-Vision/Segmentation", preselect: true } });
  if (u.pathname.startsWith("/page/")) { res.writeHead(200, { "Content-Type": "text/html" }); return res.end(pages[u.pathname.slice(6)]); }
  const roots = { "/repo/": REPO, "/raw/": RAW };
  for (const [prefix, dir] of Object.entries(roots)) {
    if (!u.pathname.startsWith(prefix)) continue;
    const file = path.join(dir, decodeURIComponent(u.pathname.slice(prefix.length)));
    if (!file.startsWith(dir) || !fs.existsSync(file)) break;
    res.writeHead(200, { "Content-Type": TYPES[path.extname(file)] || "application/octet-stream" });
    return res.end(fs.readFileSync(file));
  }
  res.writeHead(404); res.end();
}).listen(80);

// ---- 1. real extension captures -------------------------------------------
async function withExtension(extDir, fn) {
  const ctx = await chromium.launchPersistentContext("", {
    channel: "chromium", headless: true, deviceScaleFactor: 2,
    args: [`--disable-extensions-except=${extDir}`, `--load-extension=${extDir}`, "--host-resolver-rules=MAP amberglow.app 127.0.0.1"],
  });
  let [sw] = ctx.serviceWorkers();
  if (!sw) sw = await ctx.waitForEvent("serviceworker");
  const id = sw.url().split("/")[2];
  await sw.evaluate(() => chrome.storage.local.set({ serverUrl: "http://amberglow.app", token: "trk-demo-token-0000", quickSaveDestination: "auto" }));
  try { await fn({ ctx, sw, id }); } finally { await ctx.close(); }
}

async function popupShot(ctx, sw, id, file) {
  await sw.evaluate(() => chrome.storage.session.set({
    pendingSave: { url: "https://arxiv.org/pdf/memory-based-video-scene-parsing.pdf", title: "Memory Based Video Scene Parsing", at: Date.now() },
  }));
  const p = await ctx.newPage();
  await p.setViewportSize({ width: 360, height: 640 });
  await p.goto(`chrome-extension://${id}/popup.html`);
  await p.waitForSelector("#view-ready", { state: "visible" });
  await p.waitForSelector(".collection-row__suggested");
  await p.evaluate(() => document.activeElement?.blur());
  await p.mouse.move(0, 639);
  await (await p.$("body")).screenshot({ path: file });
}

// With the site already allowed: the everyday popup.
const ext2 = "/tmp/ext-granted";
fs.cpSync(`${REPO}/extension`, ext2, { recursive: true, filter: (src) => !src.includes("/dist") });
const m = JSON.parse(fs.readFileSync(`${ext2}/manifest.json`));
m.host_permissions = ["https://arxiv.org/*"];
fs.writeFileSync(`${ext2}/manifest.json`, JSON.stringify(m));
await withExtension(ext2, ({ ctx, sw, id }) => popupShot(ctx, sw, id, `${RAW}/popup-ready.png`));

// ---- 2. composed store images ---------------------------------------------
const FONT = "/repo/frontend/node_modules/@fontsource-variable/dm-sans/files/dm-sans-latin-opsz-normal.woff2";
const SHOTS = "/repo/frontend/public/screenshots/home";
const base = `
<style>
  @font-face { font-family: "DM Sans"; src: url(${FONT}) format("woff2-variations"); font-weight: 100 1000; }
  * { box-sizing: border-box; margin: 0; }
  body { font-family: "DM Sans", sans-serif; color: #1c1917; background: #fafaf9; overflow: hidden; -webkit-font-smoothing: antialiased; }
  .frame { position: relative; overflow: hidden; }
  .copy { position: absolute; left: 72px; top: 0; bottom: 0; width: 400px; display: flex; flex-direction: column; justify-content: center; }
  .kicker { font-size: 13px; letter-spacing: .14em; text-transform: uppercase; color: #b45309; font-weight: 600; margin-bottom: 18px; display: flex; align-items: center; gap: 10px; }
  .kicker i { width: 22px; height: 22px; border-radius: 6px; background: #1c1917; display: inline-block; position: relative; }
  .kicker i::before { content: ""; position: absolute; left: 5px; top: 6px; width: 12px; height: 3px; border-radius: 1px; background: #fafaf9; }
  .kicker i::after { content: ""; position: absolute; left: 9.5px; top: 6px; width: 3px; height: 11px; border-radius: 1px; background: #fafaf9; }
  h1 { font-size: 46px; line-height: 1.08; letter-spacing: -.02em; font-weight: 650; }
  p.sub { margin-top: 20px; font-size: 19px; line-height: 1.5; color: #57534e; }
  .card { position: absolute; border-radius: 14px; background: #fff; box-shadow: 0 1px 2px rgba(28,25,23,.06), 0 18px 50px -12px rgba(28,25,23,.28); overflow: hidden; border: 1px solid #e7e5e4; }
  .card img { display: block; width: 100%; }
  .browser .bar { height: 44px; background: #f5f5f4; border-bottom: 1px solid #e7e5e4; display: flex; align-items: center; gap: 8px; padding: 0 14px; }
  .browser .dot { width: 11px; height: 11px; border-radius: 50%; background: #d6d3d1; }
  .browser .url { margin-left: 14px; flex: 1; height: 26px; border-radius: 13px; background: #fff; border: 1px solid #e7e5e4; font-size: 13px; color: #78716c; display: flex; align-items: center; padding: 0 12px; }
  .browser .ext { width: 24px; height: 24px; border-radius: 6px; background: #1c1917; position: relative; box-shadow: 0 0 0 3px rgba(217,119,6,.35); }
  .browser .ext::before { content: ""; position: absolute; left: 6px; top: 7px; width: 12px; height: 3px; border-radius: 1px; background: #fafaf9; }
  .browser .ext::after { content: ""; position: absolute; left: 10.5px; top: 7px; width: 3px; height: 11px; border-radius: 1px; background: #fafaf9; }
  .pdf { background: #e7e5e4 url(${SHOTS}/hero-poster-light.webp) no-repeat; }
  .glow { position: absolute; border-radius: 50%; filter: blur(80px); background: rgba(217,119,6,.14); }
</style>`;

const copy = (kicker, title, sub) => `<div class="copy"><div class="kicker"><i></i>${kicker}</div><h1>${title}</h1><p class="sub">${sub}</p></div>`;
// The PDF page from the landing hero, shown as if open in a browser tab.
const browser = (left, top, w, h) => `
  <div class="card browser" style="left:${left}px;top:${top}px;width:${w}px;height:${h}px">
    <div class="bar"><span class="dot"></span><span class="dot"></span><span class="dot"></span><span class="url">🔒&nbsp; arxiv.org/pdf/…</span><span class="ext"></span></div>
    <div class="pdf" style="height:${h - 44}px;background-size:1920px 1080px;background-position:-760px -100px"></div>
  </div>`;

const images = {
  "screenshot-1-save": [1280, 800, `
    <div class="glow" style="left:760px;top:120px;width:420px;height:420px"></div>
    ${copy("Amberglow Importer", "Save the paper you’re reading.", "Click the icon on any PDF. It goes straight to your library, fetched with your own university, VPN or subscription access.")}
    ${browser(530, 70, 800, 680)}
    <div class="card" style="left:868px;top:122px;width:340px"><img src="/raw/popup-ready.png"></div>`],
  "screenshot-2-collections": [1280, 800, `
    <div class="glow" style="left:640px;top:160px;width:520px;height:520px"></div>
    ${copy("Organised as you save", "Filed where it belongs.", "Your library suggests the collection the paper fits best. Pick another or create one on the spot, nested as deep as you like.")}
    <div class="card" style="left:650px;top:70px;width:440px"><img src="/raw/popup-ready.png"></div>`],
  "screenshot-3-library": [1280, 800, `
    ${copy("Your library", "Ready to read, search and cite.", "Saved papers are processed like any upload: metadata looked up, summarised, and searchable with the rest of your library.")}
    <div class="card" style="left:530px;top:90px;width:1100px"><img src="${SHOTS}/library-light.webp"></div>`],
  "promo-small-440x280": [440, 280, `
    <style>body{background:#1c1917}</style>
    <div class="glow" style="left:220px;top:-60px;width:300px;height:300px;background:rgba(217,119,6,.28)"></div>
    <div style="position:absolute;left:36px;top:40px">
      <div style="width:56px;height:56px;border-radius:14px;background:#fafaf9;position:relative">
        <span style="position:absolute;left:14px;top:17px;width:28px;height:6px;border-radius:2px;background:#1c1917"></span>
        <span style="position:absolute;left:24.5px;top:17px;width:7px;height:26px;border-radius:2px;background:#1c1917"></span>
      </div>
      <div style="margin-top:26px;font-size:30px;font-weight:650;color:#fafaf9;letter-spacing:-.015em">Amberglow Importer</div>
      <div style="margin-top:10px;font-size:17px;line-height:1.4;color:#d6d3d1;width:340px">Save the paper you’re reading to your library in one click.</div>
      <div style="margin-top:18px;width:44px;height:4px;border-radius:2px;background:#d97706"></div>
    </div>`],
  "promo-marquee-1400x560": [1400, 560, `
    <style>body{background:#1c1917}.copy h1{color:#fafaf9}.copy p.sub{color:#d6d3d1}.kicker{color:#f59e0b}.kicker i{background:#fafaf9}.kicker i::before,.kicker i::after{background:#1c1917}</style>
    <div class="glow" style="left:900px;top:40px;width:460px;height:460px;background:rgba(217,119,6,.3)"></div>
    ${copy("Amberglow Importer", "Save the paper you’re reading.", "One click, your own access, straight into your research library.")}
    ${browser(640, 60, 820, 560)}
    <div class="card" style="left:990px;top:110px;width:330px"><img src="/raw/popup-ready.png"></div>`],
};

const browserCtx = await chromium.launch();
for (const [name, [w, h, body]] of Object.entries(images)) {
  pages[name] = `<!doctype html><html><head><meta charset="utf-8">${base}</head><body><div class="frame" style="width:${w}px;height:${h}px">${body}</div></body></html>`;
  const page = await browserCtx.newPage({ viewport: { width: w, height: h }, deviceScaleFactor: 1 });
  await page.goto(`http://127.0.0.1/page/${name}`);
  await page.evaluate(() => document.fonts.ready);
  await page.waitForLoadState("networkidle");
  await page.screenshot({ path: `${OUT}/${name}.png` });
}

// The icons (icons/*.png and store-assets/icon128.png) come from brand/build.py.
await browserCtx.close();
console.log("done");
process.exit(0);
