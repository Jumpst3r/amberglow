// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";

const authFetch = vi.fn();
vi.mock("../../lib/authFetch", () => ({ authFetch: (...a: unknown[]) => authFetch(...a) }));
const signInMode = vi.fn(() => "oauth" as "oauth" | "password" | null);
vi.mock("../../hooks/useSignInProviders", () => ({ useSignInMode: () => signInMode() }));

import PublicLinksSection from "./PublicLinksSection";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
  authFetch.mockReset();
  signInMode.mockReset();
  signInMode.mockReturnValue("oauth");
});

const LINKS = [
  { id: "c1", kind: "conversation", target_id: "conv-1", title: "What is scene parsing?", created_at: "2026-12-01T00:00:00Z", expires_at: new Date(Date.now() + 5 * 3_600_000).toISOString() },
  { id: "k1", kind: "collection", target_id: "col-1", title: "Scene understanding", created_at: "2026-11-01T00:00:00Z" },
];

async function mount(links: unknown[]) {
  authFetch.mockImplementation(async (_url: string, init?: RequestInit) =>
    init?.method === "DELETE"
      ? new Response('{"status":"ok"}', { status: 200 })
      : new Response(JSON.stringify({ links }), { status: 200 }));
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(<MemoryRouter><PublicLinksSection /></MemoryRouter>));
  return host;
}

describe("PublicLinksSection", () => {
  it("lists each live link with what it is and when it expires", async () => {
    const el = await mount(LINKS);
    expect(el.textContent).toContain("What is scene parsing?");
    expect(el.textContent).toContain("Conversation · Expires in 5 h");
    expect(el.textContent).toContain("Collection · No expiry");
    expect(el.querySelector('a[href="/conversation/conv-1"]')).not.toBeNull();
  });

  it("revokes a link through the route for its kind and drops it", async () => {
    const el = await mount(LINKS);
    const button = el.querySelector<HTMLButtonElement>('button[aria-label="Revoke the link to Scene understanding"]')!;
    await act(async () => button.click());
    expect(authFetch).toHaveBeenCalledWith("/api/user/share-links/k1", expect.objectContaining({ method: "DELETE" }));
    expect(el.textContent).not.toContain("Scene understanding");
    expect(el.textContent).toContain("What is scene parsing?");
  });

  it("says there are none on a server that can share", async () => {
    expect((await mount([])).textContent).toContain("No public links yet");
  });

  it("stays out of a single-user install with no links", async () => {
    signInMode.mockReturnValue("password");
    expect((await mount([])).textContent).toBe("");
  });
});
