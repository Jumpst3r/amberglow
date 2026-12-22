// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";

const leaveFor = vi.fn();
vi.mock("../lib/oauthRedirect", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/oauthRedirect")>()),
  leaveFor: (url: string) => leaveFor(url),
}));

import OAuthConsent, { ALLOW_DELAY_MS } from "./OAuthConsent";
import { safeExternalRedirect } from "../lib/oauthRedirect";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;
const fetchMock = vi.fn();

function Where() {
  const l = useLocation();
  return <p data-testid="where">{l.pathname + l.search}</p>;
}

async function open(entry: string, signedIn = true) {
  await act(async () => {
    root!.render(
      <MemoryRouter initialEntries={[entry]}>
        <Routes>
          <Route path="/oauth/consent" element={<OAuthConsent signedIn={signedIn} />} />
          <Route path="/login" element={<Where />} />
        </Routes>
      </MemoryRouter>,
    );
  });
}

const button = (label: string) =>
  [...host!.querySelectorAll("button")].find((b) => b.textContent === label) as HTMLButtonElement | undefined;

/** Lets the page sit in front of the person long enough for Allow to work. */
const settle = () => act(() => vi.advanceTimersByTimeAsync(ALLOW_DELAY_MS + 50));

const json = (status: number, body: unknown) =>
  Promise.resolve(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }));

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  leaveFor.mockReset();
  fetchMock.mockReset();
  vi.stubGlobal("fetch", fetchMock);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("OAuthConsent", () => {
  it("names the browser extension as the server's client and says what it can do", async () => {
    fetchMock.mockImplementation((url: string, init?: RequestInit) => {
      if (url === "/api/oauth/requests/x1")
        return json(200, { client_name: "Amberglow browser extension", first_party: true, scope: "extension", redirect: { kind: "extension", target: "" } });
      if (url === "/api/oauth/requests/x1/approve" && init?.method === "POST")
        return json(200, { redirect_to: "https://nbjbifokonhnlkhomcgfolpkepiaefjo.chromiumapp.org/?code=abc&state=s" });
      return json(404, {});
    });
    await open("/oauth/consent?request=x1");

    expect(host!.textContent).toContain("Connect the browser extension to your library?");
    expect(host!.textContent).not.toContain("(the name it gave itself)");
    expect(host!.textContent).toContain("the extension in this browser");
    expect(host!.textContent).toContain("It cannot open your papers");
    expect(host!.textContent).toContain("Browser extension page");

    await settle();
    await act(async () => button("Allow")!.click());
    expect(leaveFor).toHaveBeenCalledWith("https://nbjbifokonhnlkhomcgfolpkepiaefjo.chromiumapp.org/?code=abc&state=s");
  });

  it("shows who is asking and hands the code to the agent only when allowed", async () => {
    fetchMock.mockImplementation((url: string, init?: RequestInit) => {
      if (url === "/api/oauth/requests/r1") return json(200, { client_name: "Claude Code", redirect: { kind: "loopback", target: "127.0.0.1:61001" } });
      if (url === "/api/oauth/requests/r1/approve" && init?.method === "POST") return json(200, { redirect_to: "http://127.0.0.1:61001/callback?code=abc&state=s" });
      return json(404, {});
    });
    await open("/oauth/consent?request=r1");

    expect(host!.textContent).toContain("Claude Code");
    expect(host!.textContent).toContain("(the name it gave itself)");
    expect(host!.textContent).toContain("an app on this computer (127.0.0.1:61001)");
    expect(leaveFor).not.toHaveBeenCalled();

    await settle();
    await act(async () => button("Allow")!.click());
    expect(leaveFor).toHaveBeenCalledWith("http://127.0.0.1:61001/callback?code=abc&state=s");
    expect(host!.textContent).toContain("Connected");
  });

  it("sends a decline back to the agent", async () => {
    fetchMock.mockImplementation((url: string) => {
      if (url === "/api/oauth/requests/r1") return json(200, { client_name: "Cursor", redirect: { kind: "app", target: "cursor" } });
      if (url === "/api/oauth/requests/r1/deny") return json(200, { redirect_to: "cursor://cb?error=access_denied" });
      return json(404, {});
    });
    await open("/oauth/consent?request=r1");
    expect(host!.textContent).toContain("the app that opens cursor:// links");
    await act(async () => button("Decline")!.click());
    expect(leaveFor).toHaveBeenCalledWith("cursor://cb?error=access_denied");
    expect(host!.textContent).toContain("Not connected");
  });

  it("never follows a redirect that would run in this page", async () => {
    fetchMock.mockImplementation((url: string) => {
      if (url === "/api/oauth/requests/r1") return json(200, { client_name: "X", redirect: { kind: "web", target: "x.example" } });
      return json(200, { redirect_to: "javascript:alert(1)" });
    });
    await open("/oauth/consent?request=r1");
    await settle();
    await act(async () => button("Allow")!.click());
    expect(leaveFor).not.toHaveBeenCalled();
    expect(host!.textContent).toContain("This request was stopped");
  });

  it("lets Allow work only once the page has been in front for a moment", async () => {
    fetchMock.mockImplementation((url: string) => {
      if (url === "/api/oauth/requests/r1") return json(200, { client_name: "X", redirect: { kind: "web", target: "x.example" } });
      return json(200, { redirect_to: "https://x.example/cb?code=c" });
    });
    await open("/oauth/consent?request=r1");
    // A keypress or click that arrives with the page is not taken as an answer.
    expect(button("Allow")!.disabled).toBe(true);
    expect(document.activeElement).not.toBe(button("Allow"));
    expect(button("Decline")!.disabled).toBe(false);
    await settle();
    expect(button("Allow")!.disabled).toBe(false);

    // Leaving the page and coming back starts the wait again.
    await act(async () => window.dispatchEvent(new Event("blur")));
    expect(button("Allow")!.disabled).toBe(true);
    await settle();
    expect(button("Allow")!.disabled).toBe(false);
    await act(async () => button("Allow")!.click());
    expect(leaveFor).toHaveBeenCalledWith("https://x.example/cb?code=c");
  });

  it("sends a signed-out visitor through sign-in and back", async () => {
    await open("/oauth/consent?request=r1", false);
    expect(fetchMock).not.toHaveBeenCalled();
    expect(host!.querySelector("[data-testid=where]")!.textContent).toBe(
      `/login?redirect=${encodeURIComponent("/oauth/consent?request=r1")}`,
    );
  });

  it("explains a request the server stopped", async () => {
    await open("/oauth/consent?error=unknown_client", false);
    expect(host!.textContent).toContain("This app is no longer registered");
  });

  it("says when the request expired", async () => {
    fetchMock.mockImplementation(() => json(404, { code: "expired" }));
    await open("/oauth/consent?request=gone");
    expect(host!.textContent).toContain("This request has expired");
  });
});

describe("safeExternalRedirect", () => {
  it("keeps the redirects agents use", () => {
    for (const u of ["http://127.0.0.1:5000/cb?code=x", "https://claude.ai/api/mcp/auth_callback?code=x", "cursor://anysphere/cb?code=x"]) {
      expect(safeExternalRedirect(u), u).not.toBeNull();
    }
  });
  it("drops the ones that would run here", () => {
    for (const u of ["javascript:alert(1)", " JavaScript:alert(1)", "data:text/html,x", "blob:https://x/1", "not a url"]) {
      expect(safeExternalRedirect(u), u).toBeNull();
    }
  });
});
