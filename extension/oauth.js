// Signing in to the library from the extension: OAuth 2.1 with PKCE through
// the browser's identity API, against the library's own authorization server
// (backend/mcpauth). Shared by the options page, which signs in and out, and
// the service worker, which renews the access token. No secret is involved:
// the extension is a public client, and only the browser can deliver a code
// to its redirect URL.
//
// Stored in chrome.storage.local:
//   serverUrl  the library's origin
//   token      the current access token (an hour long), sent as Bearer
//   oauth      { refreshToken, expiresAt, tokenEndpoint, revocationEndpoint }
// A setup key pasted by an older version stored serverUrl and token only, and
// no oauth; it keeps working until it expires or is revoked.

/* exported OAUTH_CLIENT_ID, signInWithBrowser, refreshAccessToken, revokeSignIn, normalizeServerUrl, accessTokenNeedsRefresh */

// The client the library defines for this extension (mcpauth.ExtensionClientID).
const OAUTH_CLIENT_ID = "amberglow-browser-extension";
// Renew this long before the access token runs out.
const REFRESH_MARGIN_MS = 60_000;

// The origin of a library address the person typed, or an error. HTTPS only,
// except a library on this computer.
function normalizeServerUrl(raw) {
  let s = String(raw || "").trim();
  if (!s) throw new Error("Enter your library's address.");
  if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(s)) s = `https://${s}`;
  let u;
  try { u = new URL(s); } catch { throw new Error("That address isn't valid."); }
  const local = u.hostname === "localhost" || u.hostname === "127.0.0.1";
  if (u.protocol !== "https:" && !(local && u.protocol === "http:")) {
    throw new Error("The library must use HTTPS.");
  }
  return u.origin;
}

function base64url(bytes) {
  let s = "";
  for (const b of bytes) s += String.fromCharCode(b);
  return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function randomString(bytes) {
  return base64url(crypto.getRandomValues(new Uint8Array(bytes)));
}

async function pkceChallenge(verifier) {
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(verifier));
  return base64url(new Uint8Array(digest));
}

// The authorization server's endpoints (RFC 8414). They must be on the
// library's own origin: the extension sends its codes and tokens nowhere else.
async function discover(serverUrl) {
  let res;
  try {
    res = await fetch(`${serverUrl}/.well-known/oauth-authorization-server`, { credentials: "omit" });
  } catch {
    throw new Error("Couldn't reach your library. Check the address and your connection.");
  }
  const meta = res.ok ? await res.json().catch(() => null) : null;
  if (!meta || !meta.authorization_endpoint || !meta.token_endpoint) {
    throw new Error("This library doesn't support signing in from the extension yet: it needs an update.");
  }
  const sameOrigin = (url) => {
    try { return new URL(url).origin === serverUrl; } catch { return false; }
  };
  for (const key of ["authorization_endpoint", "token_endpoint", "revocation_endpoint"]) {
    if (meta[key] && !sameOrigin(meta[key])) {
      throw new Error("Your library's sign-in is on another address, which the extension can't use.");
    }
  }
  return {
    authorizationEndpoint: meta.authorization_endpoint,
    tokenEndpoint: meta.token_endpoint,
    revocationEndpoint: meta.revocation_endpoint || "",
  };
}

async function postForm(url, params) {
  const res = await fetch(url, {
    method: "POST",
    credentials: "omit",
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams(params).toString(),
  });
  const data = await res.json().catch(() => ({}));
  return { res, data };
}

// What storage keeps from a token response.
function storedTokens(data, endpoints) {
  if (!data.access_token || !data.refresh_token) throw new Error("The library sent an incomplete answer. Try again.");
  return {
    token: data.access_token,
    oauth: {
      refreshToken: data.refresh_token,
      expiresAt: Date.now() + Math.max(60, Number(data.expires_in) || 3600) * 1000,
      tokenEndpoint: endpoints.tokenEndpoint,
      revocationEndpoint: endpoints.revocationEndpoint,
    },
  };
}

// Opens the library's sign-in in a browser window: the person signs in if
// they need to and allows the extension. Returns { serverUrl, token, oauth }
// for storage. Must start from a click.
async function signInWithBrowser(rawServerUrl) {
  const serverUrl = normalizeServerUrl(rawServerUrl);
  const endpoints = await discover(serverUrl);
  const redirectUri = chrome.identity.getRedirectURL();
  const verifier = randomString(48);
  const state = randomString(16);
  const url = new URL(endpoints.authorizationEndpoint);
  url.search = new URLSearchParams({
    response_type: "code",
    client_id: OAUTH_CLIENT_ID,
    redirect_uri: redirectUri,
    code_challenge: await pkceChallenge(verifier),
    code_challenge_method: "S256",
    state,
  }).toString();

  let finalUrl;
  try {
    finalUrl = await chrome.identity.launchWebAuthFlow({ url: url.toString(), interactive: true });
  } catch (err) {
    // Closing the window, or the library refusing the request before it
    // reached the consent page.
    throw new Error(/cancel|closed|did not approve/i.test(String(err?.message)) ? "Sign-in was cancelled." : "Sign-in didn't complete. Try again.");
  }
  const back = new URL(finalUrl);
  if (back.searchParams.get("state") !== state) throw new Error("Sign-in didn't complete. Try again.");
  const error = back.searchParams.get("error");
  if (error === "access_denied") throw new Error("You declined the connection, so nothing was connected.");
  if (error) throw new Error("Your library refused the sign-in. Try again.");
  const code = back.searchParams.get("code");
  if (!code) throw new Error("Sign-in didn't complete. Try again.");

  const { res, data } = await postForm(endpoints.tokenEndpoint, {
    grant_type: "authorization_code",
    code,
    code_verifier: verifier,
    client_id: OAUTH_CLIENT_ID,
    redirect_uri: redirectUri,
  });
  if (!res.ok) throw new Error("Your library refused the sign-in. Try again.");
  return { serverUrl, ...storedTokens(data, endpoints) };
}

// Renews the access token with the stored refresh token. Returns the new
// { token, oauth }, null when the sign-in has ended (disconnected in the
// library, signed out everywhere, unused for too long), and throws when the
// library could not be reached, which ends nothing.
async function refreshAccessToken(oauth) {
  const { res, data } = await postForm(oauth.tokenEndpoint, {
    grant_type: "refresh_token",
    refresh_token: oauth.refreshToken,
    client_id: OAUTH_CLIENT_ID,
  });
  if (res.ok) return storedTokens(data, oauth);
  if (res.status === 400 || res.status === 401) return null;
  throw new Error(`Couldn't renew the library connection: HTTP ${res.status}`);
}

// Hands the refresh token back (RFC 7009), so disconnecting here also
// removes this browser from the library's connected list. Best-effort.
async function revokeSignIn(oauth) {
  if (!oauth?.revocationEndpoint || !oauth.refreshToken) return;
  try {
    await postForm(oauth.revocationEndpoint, {
      token: oauth.refreshToken,
      token_type_hint: "refresh_token",
      client_id: OAUTH_CLIENT_ID,
    });
  } catch { /* the library will end it when it goes unused */ }
}

// Whether the stored access token is about to run out and should be renewed
// before the next request.
function accessTokenNeedsRefresh(oauth) {
  return !!oauth && Date.now() > Number(oauth.expiresAt || 0) - REFRESH_MARGIN_MS;
}
