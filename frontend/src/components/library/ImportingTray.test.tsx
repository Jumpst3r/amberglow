// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import ImportingTray from "./ImportingTray";
import type { UploadJob } from "../../types/library";
import type { QueuedFileInfo } from "../UploadPage";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

const card: QueuedFileInfo = {
  localId: "local-1", fileName: "paper.pdf", title: "paper", authors: "", collection: "", isResearchPaper: false,
};

function job(over: Partial<UploadJob>): UploadJob {
  return {
    id: "j1", file_name: "paper.pdf", stage: "queued", created_at: new Date(Date.now()).toISOString(),
    chunks_count: 0, is_research_paper: true, type: "pdf", ...over,
  };
}

function render(cards: QueuedFileInfo[], jobs: UploadJob[], batchJobs: UploadJob[] = [], shownOnPage = false) {
  const byName = new Map(jobs.map((j) => [j.file_name, j]));
  act(() => root!.render(
    <ImportingTray
      placeholderCards={cards}
      jobByFileName={byName}
      allJobs={jobs}
      onProgressModalOpen={() => {}}
      onCancelJob={() => {}}
      onRetryJob={() => {}}
      batchJobs={batchJobs}
      shownOnPage={shownOnPage}
    />,
  ));
}

const tray = () => document.querySelector(".importing-tray");
const text = () => tray()?.textContent ?? "";

beforeEach(() => {
  vi.useFakeTimers();
  window.localStorage.setItem("importing-tray:expanded", "1");
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  document.getElementById("bottom-stack")?.remove();
  window.localStorage.clear();
  vi.useRealTimers();
});

describe("ImportingTray", () => {
  it("names a file the Add dialog is still reading as the dialog does, with no estimate", () => {
    render([card], []);
    expect(text()).toContain("Reading metadata");
    expect(text()).not.toContain("Waiting");
    act(() => { vi.advanceTimersByTime(20_000); });
    render([card], []);
    expect(text()).not.toMatch(/left/);
  });

  it("gives no time left while the file waits in the queue", () => {
    render([card], [job({ stage: "queued" })]);
    act(() => { vi.advanceTimersByTime(15_000); });
    render([card], [job({ stage: "queued" })]);
    expect(text()).not.toMatch(/left/);
  });

  it("says the paper was added before it goes", () => {
    render([card], [job({ stage: "extracting" })]);
    render([], []);
    expect(text()).toContain("1 paper added");
    act(() => { vi.advanceTimersByTime(6000); });
    expect(tray()).toBeNull();
  });

  it("does not count a file dropped before it had a job as added", () => {
    render([card], []);
    render([], []);
    expect(tray()).toBeNull();
  });

  it("does not spin while the only import waits for the reader", () => {
    const review = job({
      id: "b1", type: "refimport", file_name: "refs.bib", stage: "awaiting_review",
      batch: { processed: 2, total: 2, with_pdf: 0, fetched_pdf: 0, references: 1, duplicates: 0, error_count: 0, conflicts: 1 },
    });
    render([], [], [review]);
    expect(text()).toContain("1 to review");
    expect(document.querySelector(".importing-tray__icon-spin")).toBeNull();
    expect(document.querySelector(".importing-tray__icon-waiting")).not.toBeNull();
  });

  it("stands down while the page shows the same papers, but not for a failure", () => {
    render([card], [job({ stage: "extracting" })], [], true);
    expect(tray()).toBeNull();
    render([card], [job({ stage: "failed", error: "timeout" })], [], true);
    expect(text()).toContain("Failed");
  });

  it("offers Retry only where it can help", () => {
    const retry = () => document.querySelector(".importing-tray__row-retry");
    render([], [job({ stage: "failed", error: "timeout" })]);
    expect(retry()).not.toBeNull();
    render([], [job({ stage: "failed", error: "PDF appears to be scanned or image-only; OCR is not supported" })]);
    expect(retry()).toBeNull();
  });
});
