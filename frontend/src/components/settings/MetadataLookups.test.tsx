// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";

const authFetch = vi.fn();
vi.mock("../../lib/authFetch", () => ({ authFetch: (...a: unknown[]) => authFetch(...a) }));

import MetadataLookups from "./MetadataLookups";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
  authFetch.mockReset();
});

const prefs = (off: Partial<Record<string, boolean>>) => ({
  disable_opencitations: false,
  disable_dblp: false,
  disable_crossref: false,
  disable_openalex: false,
  ...off,
});

async function mount(stored: Record<string, boolean>) {
  authFetch.mockImplementation(async (_url: string, init?: RequestInit) =>
    new Response(JSON.stringify(init?.method === "PATCH" ? { ...stored, ...JSON.parse(String(init.body)) } : stored), { status: 200 }));
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(<MetadataLookups />));
  return host;
}

const sw = (el: HTMLElement, label: string) => el.querySelector<HTMLButtonElement>(`[role="switch"][aria-label="${label}"]`)!;

describe("MetadataLookups", () => {
  it("says what a source receives while on, and what is missing while off", async () => {
    const el = await mount(prefs({ disable_crossref: true }));
    expect(el.textContent).toContain("Receives the DOI of the paper being looked up.");
    expect(el.textContent).toContain("Off: no author pages");
    expect(sw(el, "Crossref").getAttribute("aria-checked")).toBe("false");
    expect(sw(el, "All metadata lookups").getAttribute("aria-checked")).toBe("true");
  });

  it("turns every source off with the switch for all of them", async () => {
    const el = await mount(prefs({}));
    await act(async () => sw(el, "All metadata lookups").click());
    const [, init] = authFetch.mock.calls.find(([, i]) => i?.method === "PATCH")!;
    expect(JSON.parse(init.body)).toEqual({ disable_opencitations: true, disable_crossref: true, disable_openalex: true });
    expect(sw(el, "All metadata lookups").getAttribute("aria-checked")).toBe("false");
  });
});
