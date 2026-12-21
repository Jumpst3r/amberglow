// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { BrowserRouter, useLocation, useNavigate } from "react-router-dom";

vi.mock("../lib/authFetch", () => ({ authFetch: vi.fn(async () => new Response("{}", { status: 200 })) }));

import { LibraryScopeProvider, useLibraryScope } from "./LibraryScopeContext";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;
const api: {
  setScope?: (s: string, o?: { replace?: boolean }) => void;
  navigate?: (to: string) => void;
  scope?: string;
  path?: string;
} = {};

function Probe() {
  const { scope, setScope } = useLibraryScope();
  const navigate = useNavigate();
  const location = useLocation();
  api.setScope = setScope;
  api.navigate = navigate;
  api.scope = scope;
  api.path = `${location.pathname}${location.search}`;
  return null;
}

async function mount(at: string) {
  window.history.replaceState(null, "", at);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(
    <BrowserRouter>
      <LibraryScopeProvider
        enabled={false} collections={[]} collectionDetails={[]} collectionFolders={[]}
        sharedCollections={[]} documents={[]} onCollectionsChange={() => {}}
      >
        <Probe />
      </LibraryScopeProvider>
    </BrowserRouter>,
  ));
}

async function back() {
  await act(async () => {
    const popped = new Promise((resolve) => window.addEventListener("popstate", resolve, { once: true }));
    window.history.back();
    await popped;
  });
}

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

describe("the library's shelf in the address (UI audit #47)", () => {
  it("opens the shelf the address names", async () => {
    await mount("/library?shelf=unfiled");
    expect(api.scope).toBe("__uncategorized");
  });

  it("writes a picked shelf into the address, and Back steps out of it", async () => {
    await mount("/library");
    await act(async () => api.setScope!("Thesis"));
    expect(api.path).toBe("/library?collection=Thesis");
    expect(api.scope).toBe("Thesis");
    await act(async () => api.setScope!("__trash"));
    expect(api.path).toBe("/library?shelf=trash");
    await back();
    expect(api.scope).toBe("Thesis");
    await back();
    expect(api.scope).toBe("");
  });

  it("keeps the shelf when a paper is opened, and when the library is reached from elsewhere", async () => {
    await mount("/library?collection=Thesis");
    await act(async () => api.navigate!("/library/doc/abc"));
    expect(api.path).toBe("/library/doc/abc?collection=Thesis");
    expect(api.scope).toBe("Thesis");
    await act(async () => api.navigate!("/chat"));
    expect(api.scope).toBe("Thesis");
    await act(async () => api.navigate!("/library"));
    expect(api.path).toBe("/library?collection=Thesis");
  });

  it("does not touch the address off the library's list routes", async () => {
    await mount("/chat");
    await act(async () => api.setScope!("Thesis"));
    expect(api.path).toBe("/chat");
    expect(api.scope).toBe("Thesis");
  });

  it("replaces rather than pushes a correction", async () => {
    await mount("/library");
    await act(async () => api.setScope!("Old"));
    await act(async () => api.setScope!("New", { replace: true }));
    expect(api.path).toBe("/library?collection=New");
    await back();
    expect(api.scope).toBe("");
  });
});
