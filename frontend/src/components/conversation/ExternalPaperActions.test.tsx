// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";
import type { Source } from "../../types/conversation";

vi.mock("../../lib/discoveredImport", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/discoveredImport")>()),
  importDiscoveredPaper: vi.fn(),
  addDiscoveredReference: vi.fn(),
}));

import { addDiscoveredReference, importDiscoveredPaper } from "../../lib/discoveredImport";
import ExternalPaperActions from "./ExternalPaperActions";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

function mount(node: React.ReactNode) {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(<MemoryRouter>{node}</MemoryRouter>));
  return host;
}

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  vi.mocked(importDiscoveredPaper).mockReset();
  vi.mocked(addDiscoveredReference).mockReset();
});

const source: Source = {
  doc_id: "external:10.1/x", file_name: "Outside Paper", description: "Outside Paper", page: 0,
  text: "a synthetic abstract", score: 0.6, version: "2024", external: true, doi: "10.1/x", url: "https://doi.org/10.1/x",
};

async function click(el: Element | null | undefined) {
  await act(async () => { (el as HTMLElement).click(); });
}

function buttonNamed(el: HTMLElement, text: string) {
  return [...el.querySelectorAll("button")].find((b) => b.textContent?.includes(text));
}

describe("adding a paper from outside the library to it (UI audit #27)", () => {
  it("says a paper the library already holds is there, links to it, and drops 'Not in your library'", async () => {
    vi.mocked(importDiscoveredPaper).mockResolvedValue({ status: "not_oa", landingUrl: "https://doi.org/10.1/x" });
    vi.mocked(addDiscoveredReference).mockResolvedValue({ status: "duplicate", docId: "doc-1" });
    const el = mount(<ExternalPaperActions source={source} />);
    expect(el.querySelector(".external-paper__badge")?.textContent).toBe("Not in your library");

    await click(buttonNamed(el, "Add to library"));
    await click(buttonNamed(el, "Add without PDF"));

    expect(el.textContent).toContain("Already in your library");
    expect(el.textContent).not.toContain("Being added");
    expect(el.querySelector(".external-paper__badge")).toBeNull();
    const open = [...el.querySelectorAll("a")].find((a) => a.textContent === "Open");
    expect(open?.getAttribute("href")).toBe("/library/doc/doc-1");
  });

  it("shows why an add failed, and keeps the paper marked as outside the library", async () => {
    vi.mocked(importDiscoveredPaper).mockResolvedValue({ status: "not_oa", landingUrl: "https://doi.org/10.1/x" });
    vi.mocked(addDiscoveredReference).mockResolvedValue({ status: "error", message: "No record found for that DOI." });
    const el = mount(<ExternalPaperActions source={source} />);

    await click(buttonNamed(el, "Add to library"));
    await click(buttonNamed(el, "Add without PDF"));

    expect(el.querySelector("[role=alert]")?.textContent).toBe("No record found for that DOI.");
    expect(el.querySelector(".external-paper__badge")?.textContent).toBe("Not in your library");
  });

  it("drops 'Not in your library' once the paper is on its way", async () => {
    vi.mocked(importDiscoveredPaper).mockResolvedValue({ status: "done" });
    const el = mount(<ExternalPaperActions source={source} />);

    await click(buttonNamed(el, "Add to library"));

    expect(el.textContent).toContain("Being added to your library");
    expect(el.querySelector(".external-paper__badge")).toBeNull();
  });
});
