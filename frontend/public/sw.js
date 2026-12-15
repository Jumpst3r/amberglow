/* The app's service worker. Deliberately small.
 *
 * It does two things and nothing else:
 *  - Content-hashed files under /assets/ are kept once fetched, so a phone on
 *    a poor connection opens the app from what it already has. A hashed URL
 *    never changes content, so there is nothing to revalidate.
 *  - A page load that cannot reach the network gets the last app shell
 *    (index.html) instead of the browser's offline page.
 *
 * It never touches /api/ (auth, streaming answers, uploads), never caches a
 * non-GET request, and fetches every page load from the network first, so a
 * deploy is picked up on the next visit exactly as without it.
 *
 * To retire it, ship a version whose activate handler deletes every cache
 * and calls self.registration.unregister().
 */

const SHELL_CACHE = "shell-v1";
// v2: v1 may hold pdf.js's worker served as application/octet-stream, which
// no browser runs. Activating drops it.
const ASSET_CACHE = "assets-v2";
const MAX_ASSETS = 120;

self.addEventListener("install", () => {
  self.skipWaiting();
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== SHELL_CACHE && k !== ASSET_CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  );
});

// A script or style sheet served with a type the browser won't run, such as
// an .mjs file from an nginx that doesn't map it. Cached, it would stay broken:
// a hashed URL is never fetched again.
function wrongType(url, res) {
  if (!/\.(m?js|css)$/.test(url.pathname)) return false;
  const type = (res.headers.get("content-type") || "").split(";")[0].trim();
  return type === "" || type === "application/octet-stream" || type === "text/plain";
}

async function trimAssets() {
  const cache = await caches.open(ASSET_CACHE);
  const keys = await cache.keys();
  // Oldest first: Cache keeps insertion order.
  for (let i = 0; i < keys.length - MAX_ASSETS; i++) await cache.delete(keys[i]);
}

self.addEventListener("fetch", (event) => {
  const req = event.request;
  if (req.method !== "GET") return;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;
  if (url.pathname.startsWith("/api/") || url.pathname.startsWith("/mcp")) return;

  if (req.mode === "navigate") {
    // Add-in panes and file downloads are not the app shell.
    if (url.pathname.startsWith("/addins/") || url.pathname.startsWith("/downloads/")) return;
    event.respondWith(
      fetch(req)
        .then((res) => {
          // Only an HTML page may stand in for the shell offline.
          if (res.ok && (res.headers.get("content-type") || "").startsWith("text/html")) {
            const copy = res.clone();
            caches.open(SHELL_CACHE).then((c) => c.put("/index.html", copy));
          }
          return res;
        })
        .catch(() => caches.match("/index.html").then((cached) => cached || Response.error())),
    );
    return;
  }

  if (url.pathname.startsWith("/assets/")) {
    event.respondWith(
      caches.open(ASSET_CACHE).then((cache) =>
        cache.match(req).then((hit) => {
          if (hit) return hit;
          return fetch(req).then((res) => {
            if (res.ok && !wrongType(url, res)) {
              cache.put(req, res.clone());
              void trimAssets();
            }
            return res;
          });
        }),
      ),
    );
  }
});
