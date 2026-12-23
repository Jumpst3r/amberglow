// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import BackfillFiguresJob from "./AdminBackfillFigures";
import { timeLeft } from "./format";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

async function mount(status: unknown) {
  const fetchMock = vi.fn<typeof fetch>(async () => new Response(JSON.stringify(status), { status: 200 }));
  vi.stubGlobal("fetch", fetchMock);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(<BackfillFiguresJob />));
  return { el: host, fetchMock };
}

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  vi.unstubAllGlobals();
});

const counters = { total: 0, processed: 0, failed: 0, with_none: 0, figures: 0, tables: 0 };

describe("BackfillFiguresJob", () => {
  it("shows how far a run is", async () => {
    const { el } = await mount({
      running: true, status: "running", started_at: new Date(Date.now() - 60_000).toISOString(), remaining: 0,
      counters: { ...counters, total: 200, processed: 50, failed: 1, figures: 300, tables: 120 },
    });
    expect(el.querySelector('[role="progressbar"]')!.getAttribute("aria-valuenow")).toBe("25");
    expect(el.textContent).toContain("about 3 min left");
    expect([...el.querySelectorAll("button")].map((b) => b.textContent)).toContain("Stop");
  });

  it("starts a run", async () => {
    const { el, fetchMock } = await mount({ running: false, status: "", remaining: 12, counters });
    expect(el.textContent).toContain("12 papers to read");
    await act(async () => [...el.querySelectorAll("button")].find((b) => b.textContent === "Run now")!.click());
    expect(fetchMock.mock.calls.some(([url, init]) => String(url) === "/api/admin/backfill-figures" && init?.method === "POST")).toBe(true);
  });

  it("has nothing to start when every paper is read", async () => {
    const { el } = await mount({ running: false, status: "", remaining: 0, counters });
    expect([...el.querySelectorAll("button")].find((b) => b.textContent === "Nothing to do")!.disabled).toBe(true);
  });
});

describe("timeLeft", () => {
  it("waits for a pace, then goes by it", () => {
    const now = Date.parse("2026-01-01T01:00:00Z");
    expect(timeLeft("2026-01-01T00:59:00Z", 2, 100, now)).toBe("");
    expect(timeLeft("2026-01-01T00:59:00Z", 10, 11, now)).toBe("less than a minute left");
    expect(timeLeft("2026-01-01T00:00:00Z", 100, 1000, now)).toBe("about 9 h left");
    expect(timeLeft("2026-01-01T00:00:00Z", 100, 100, now)).toBe("");
  });
});
