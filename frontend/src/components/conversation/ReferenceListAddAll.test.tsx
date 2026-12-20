// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";
import type { CitationItem, Source } from "../../types/conversation";

vi.mock("../../lib/discoveredImport", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/discoveredImport")>()),
  importDiscoveredPaper: vi.fn(),
  addDiscoveredReference: vi.fn(),
}));

import { addDiscoveredReference, importDiscoveredPaper } from "../../lib/discoveredImport";
import ReferenceList from "./ReferenceList";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  vi.useRealTimers();
  vi.mocked(importDiscoveredPaper).mockReset();
  vi.mocked(addDiscoveredReference).mockReset();
});

const outside = (n: number): Source => ({
  doc_id: `external:10.1/p${n}`, file_name: `Outside ${n}`, description: `Outside ${n}`, page: 0,
  text: `abstract ${n}`, score: 0.5, version: "2024", external: true, doi: `10.1/p${n}`,
});
const sources = [outside(1), outside(2), outside(3)];
const cited = sources.map((_, i) => ({ displayNum: i + 1, sourceIndex: i + 1, verbatimQuote: `quote ${i + 1}` }) as CitationItem);

const button = (text: string) => [...host!.querySelectorAll("button")].find((b) => b.textContent?.includes(text));

describe("Add all, then the rest without PDF", () => {
  it("adds the papers with a PDF, and offers to add the others without one", async () => {
    vi.useFakeTimers();
    vi.mocked(importDiscoveredPaper).mockImplementation(async ({ doi }) =>
      doi === "10.1/p1" ? { status: "done" } : { status: "not_oa", landingUrl: `https://doi.org/${doi}` });
    vi.mocked(addDiscoveredReference).mockResolvedValue({ status: "reference" });

    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
    act(() => root!.render(<MemoryRouter><ReferenceList citedItems={cited} sources={sources} activePdf={null} onOpenPdf={vi.fn()} /></MemoryRouter>));
    expect(button("Add the other")).toBeUndefined();

    await act(async () => { button("Add all 3 to library")!.click(); });
    await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
    expect(importDiscoveredPaper).toHaveBeenCalledTimes(3);
    expect(host.textContent).toContain("Being added to your library");
    const rest = button("Add the other 2 without PDF");
    expect(rest).toBeTruthy();

    await act(async () => { rest!.click(); });
    await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
    expect(vi.mocked(addDiscoveredReference).mock.calls.map(([a]) => a.doi).sort()).toEqual(["10.1/p2", "10.1/p3"]);
    expect(host.textContent?.match(/Added without PDF/g)).toHaveLength(2);
    expect(button("Add the other")).toBeUndefined();
  });
});
