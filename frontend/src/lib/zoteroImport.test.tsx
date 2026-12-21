import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import BatchImportRow from "../components/library/BatchImportRow";
import { batchAdded, batchDoneText, batchFraction, batchProgressText, batchTally, missingFilesPhrase, previewTally } from "./zoteroImport";
import type { UploadJob } from "../types/library";

function job(over: Partial<UploadJob>): UploadJob {
  return {
    id: "j1", file_name: "My Library.zip", stage: "importing", created_at: "", chunks_count: 0,
    is_research_paper: false, type: "zotero-import",
    batch: { processed: 30, total: 120, with_pdf: 12, fetched_pdf: 3, references: 15, duplicates: 3, error_count: 0 },
    ...over,
  };
}

describe("batch import helpers", () => {
  it("reports item progress while adding papers", () => {
    expect(batchProgressText(job({}))).toBe("30 of 120");
    expect(batchFraction(job({}))).toBeCloseTo(0.05 + 0.95 * 0.25);
  });
  it("names earlier stages", () => {
    expect(batchProgressText(job({ stage: "parsing" }))).toBe("Reading library");
    expect(batchFraction(job({ stage: "done" }))).toBe(1);
  });
  it("tallies without zeros", () => {
    const b = job({}).batch;
    expect(batchAdded(b)).toBe(27);
    expect(batchTally(b)).toEqual(["12 with PDF (3 open-access)", "15 without PDF", "3 already in library"]);
    expect(batchTally({ ...b!, with_pdf: 0, fetched_pdf: 0, duplicates: 0 })).toEqual(["15 without PDF"]);
  });
});

describe("BatchImportRow", () => {
  const noop = () => {};
  it("shows progress and a stop control while running", () => {
    const html = renderToStaticMarkup(<BatchImportRow job={job({})} onCancel={noop} onDismiss={noop} />);
    expect(html).toContain("Zotero library · My Library.zip");
    expect(html).toContain("30 of 120");
    expect(html).toContain("Stop import");
    expect(html).not.toContain("Dismiss");
  });
  it("keeps the outcome once done", () => {
    const html = renderToStaticMarkup(<BatchImportRow job={job({ stage: "done", batch: { processed: 120, total: 120, with_pdf: 50, fetched_pdf: 10, references: 60, duplicates: 10, error_count: 2, errors: ["A: no title", "B: x"] } })} onCancel={noop} onDismiss={noop} />);
    expect(html).toContain("Added 110 papers");
    expect(html).toContain("2 problems");
    expect(html).toContain("Dismiss");
  });
  it("says a cancelled import was stopped, not failed", () => {
    const html = renderToStaticMarkup(<BatchImportRow job={job({ stage: "failed", error: "cancelled by user" })} onCancel={noop} onDismiss={noop} />);
    expect(html).toContain("Stopped");
    expect(html).not.toContain("cancelled by user");
  });
});

describe("missing files", () => {
  it("are counted in the preview", () => {
    const p = { total: 10, duplicates: 0, with_pdf: 6, without_pdf: 4, notes: 0, collections: 0, tags: 0, missing_files: 3 };
    expect(previewTally(p)).toContain("3 files not in the export");
    expect(missingFilesPhrase(1)).toBe("1 file not in the export");
  });
  it("say how many PDFs came from web snapshots", () => {
    const p = { total: 10, duplicates: 0, with_pdf: 6, without_pdf: 4, notes: 0, collections: 0, tags: 0, snapshots: 2 };
    expect(previewTally(p)).toContain("6 with PDF (2 from web snapshots)");
    const b = { processed: 10, total: 10, with_pdf: 6, fetched_pdf: 1, snapshot_pdf: 2, references: 4, duplicates: 0, error_count: 0 };
    expect(batchTally(b)[0]).toBe("6 with PDF (1 open-access, 2 from web snapshots)");
  });
});

describe("reference-file imports", () => {
  const noop = () => {};
  const refs = (over: Partial<UploadJob>) => job({ type: "refimport", file_name: "refs.bib", ...over });
  it("count a paper added without its PDF as one, and the skipped duplicate apart", () => {
    const b = { processed: 2, total: 2, with_pdf: 0, fetched_pdf: 0, references: 1, duplicates: 1, error_count: 0 };
    expect(batchTally(b)).toEqual(["1 without PDF", "1 already in library"]);
    const html = renderToStaticMarkup(<BatchImportRow job={refs({ stage: "done", batch: b })} onCancel={noop} onDismiss={noop} />);
    expect(html).toContain("Added 1 paper");
    expect(html).toContain("1 without PDF");
    expect(html).not.toContain("with PDF");
  });
  it("report merged duplicates without calling them added", () => {
    const b = { processed: 1, total: 1, with_pdf: 0, fetched_pdf: 0, references: 0, merged: 1, duplicates: 0, error_count: 0 };
    expect(batchAdded(b)).toBe(0);
    expect(batchDoneText(b)).toBe("No new papers added");
    expect(batchTally(b)).toEqual(["1 merged into an existing paper"]);
  });
  it("show what was added while the duplicates wait for review", () => {
    const b = { processed: 2, total: 3, with_pdf: 0, fetched_pdf: 0, references: 2, duplicates: 0, error_count: 0, conflicts: 1 };
    expect(batchProgressText(refs({ stage: "awaiting_review", batch: b }))).toBe("1 to review · 2 added");
    expect(batchProgressText(refs({ stage: "awaiting_review", batch: { ...b, references: 0 } }))).toBe("1 to review");
  });
});
