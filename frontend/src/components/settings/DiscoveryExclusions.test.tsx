// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";

const authFetch = vi.fn();
vi.mock("../../lib/authFetch", () => ({ authFetch: (...a: unknown[]) => authFetch(...a) }));

import DiscoveryExclusions from "./DiscoveryExclusions";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement;
afterEach(() => { act(() => root?.unmount()); root = null; authFetch.mockReset(); });

async function mount(put: () => Response) {
  authFetch.mockImplementation(async (_url: string, init?: RequestInit) =>
    init?.method === "PUT" ? put() : new Response(JSON.stringify({ collections: ["ML/Robustness", "Teaching"] })));
  host = document.createElement("div");
  root = createRoot(host);
  await act(async () => root!.render(<DiscoveryExclusions />));
}

describe("DiscoveryExclusions", () => {
  it("lists what is out of discovery and puts one back", async () => {
    await mount(() => new Response(JSON.stringify({ collections: ["Teaching"] })));
    expect(host.textContent).toContain("ML / Robustness");
    await act(async () => host.querySelector("button")!.click());
    const put = authFetch.mock.calls.find(([, i]) => i?.method === "PUT")!;
    expect(put[0]).toBe("/api/user/discovery-exclusions");
    expect(JSON.parse(put[1].body)).toEqual({ collection: "ML/Robustness", excluded: false });
    expect(host.textContent).not.toContain("Robustness");
    expect(host.textContent).toContain("Teaching");
  });

  it("keeps the row and says so when it was not saved", async () => {
    await mount(() => new Response("{}", { status: 500 }));
    await act(async () => host.querySelector("button")!.click());
    expect(host.textContent).toContain("ML / Robustness");
    expect(host.textContent).toContain("Couldn't save that");
  });
});
