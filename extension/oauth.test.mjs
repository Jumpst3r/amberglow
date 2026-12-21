// The extension's sign-in (oauth.js) against a stand-in for the browser's
// identity API and the library. Run with: node extension/oauth.test.mjs
import assert from "node:assert/strict";
import { createHash, webcrypto } from "node:crypto";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const SERVER = "https://papers.example";
const REDIRECT = "https://nbjbifokonhnlkhomcgfolpkepiaefjo.chromiumapp.org/";

function load({ metadata, approve = true, tokenStatus = 200 } = {}) {
  const calls = [];
  const json = (status, body) => ({ ok: status >= 200 && status < 300, status, json: async () => body });
  const fetch = async (url, init = {}) => {
    calls.push({ url, init });
    if (url === `${SERVER}/.well-known/oauth-authorization-server`) {
      return json(200, metadata ?? {
        authorization_endpoint: `${SERVER}/api/oauth/authorize`,
        token_endpoint: `${SERVER}/api/oauth/token`,
        revocation_endpoint: `${SERVER}/api/oauth/revoke`,
      });
    }
    if (url === `${SERVER}/api/oauth/token`) {
      const form = new URLSearchParams(init.body);
      if (tokenStatus !== 200) return json(tokenStatus, { error: "invalid_grant" });
      return json(200, { access_token: `access-for-${form.get("grant_type")}`, refresh_token: "r2", expires_in: 3600, scope: "extension" });
    }
    if (url === `${SERVER}/api/oauth/revoke`) return json(200, {});
    return json(404, {});
  };
  let authorizeUrl = null;
  const chrome = {
    identity: {
      getRedirectURL: () => REDIRECT,
      // The browser's part: the library's consent page, then the redirect.
      launchWebAuthFlow: async ({ url, interactive }) => {
        assert.equal(interactive, true);
        authorizeUrl = new URL(url);
        const state = authorizeUrl.searchParams.get("state");
        return approve
          ? `${REDIRECT}?code=the-code&state=${encodeURIComponent(state)}`
          : `${REDIRECT}?error=access_denied&state=${encodeURIComponent(state)}`;
      },
    },
  };
  const context = vm.createContext({ fetch, chrome, crypto: webcrypto, btoa, URL, URLSearchParams, TextEncoder, Date, Math, Number, String, Error, Uint8Array });
  vm.runInContext(readFileSync(new URL("./oauth.js", import.meta.url), "utf8"), context);
  return { context, calls, authorize: () => authorizeUrl };
}

// Sign-in: PKCE S256, the fixed client and the browser's redirect URL, and
// the code exchanged with the verifier the challenge was made from.
{
  const { context, calls, authorize } = load();
  const conn = await context.signInWithBrowser("papers.example/");
  const q = authorize().searchParams;
  assert.equal(authorize().origin + authorize().pathname, `${SERVER}/api/oauth/authorize`);
  assert.equal(q.get("client_id"), "amberglow-browser-extension");
  assert.equal(q.get("redirect_uri"), REDIRECT);
  assert.equal(q.get("response_type"), "code");
  assert.equal(q.get("code_challenge_method"), "S256");
  const exchange = new URLSearchParams(calls.find((c) => c.url.endsWith("/api/oauth/token")).init.body);
  assert.equal(exchange.get("grant_type"), "authorization_code");
  assert.equal(exchange.get("code"), "the-code");
  const verifier = exchange.get("code_verifier");
  assert.ok(verifier.length >= 43 && verifier.length <= 128);
  assert.equal(createHash("sha256").update(verifier).digest("base64url"), q.get("code_challenge"));
  assert.equal(conn.serverUrl, SERVER);
  assert.equal(conn.token, "access-for-authorization_code");
  assert.equal(conn.oauth.refreshToken, "r2");
  assert.ok(conn.oauth.expiresAt > Date.now() + 59 * 60_000);
}

// Declining, and a server whose endpoints are elsewhere, connect nothing.
{
  const { context } = load({ approve: false });
  await assert.rejects(context.signInWithBrowser(SERVER), /declined/);
}
{
  const { context } = load({ metadata: { authorization_endpoint: "https://evil.example/a", token_endpoint: `${SERVER}/api/oauth/token` } });
  await assert.rejects(context.signInWithBrowser(SERVER), /another address/);
}
{
  const { context } = load({ metadata: {} });
  await assert.rejects(context.signInWithBrowser(SERVER), /needs an update/);
}
assert.throws(() => load().context.normalizeServerUrl("http://papers.example"), /HTTPS/);
assert.equal(load().context.normalizeServerUrl("http://localhost:8080/app"), "http://localhost:8080");

// Renewal: new tokens, or null once the library has ended the sign-in.
{
  const { context } = load();
  const next = await context.refreshAccessToken({ refreshToken: "r1", tokenEndpoint: `${SERVER}/api/oauth/token`, revocationEndpoint: "" });
  assert.equal(next.token, "access-for-refresh_token");
  assert.equal(context.accessTokenNeedsRefresh(next.oauth), false);
  assert.equal(context.accessTokenNeedsRefresh({ expiresAt: Date.now() + 30_000 }), true);
}
{
  const { context } = load({ tokenStatus: 400 });
  assert.equal(await context.refreshAccessToken({ refreshToken: "r1", tokenEndpoint: `${SERVER}/api/oauth/token` }), null);
}

// Signing out hands the refresh token back.
{
  const { context, calls } = load();
  await context.revokeSignIn({ refreshToken: "r9", revocationEndpoint: `${SERVER}/api/oauth/revoke` });
  const body = new URLSearchParams(calls.at(-1).init.body);
  assert.equal(body.get("token"), "r9");
  assert.equal(body.get("client_id"), "amberglow-browser-extension");
}

console.log("Extension sign-in works.");
