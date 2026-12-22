// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";

const authFetch = vi.fn();
vi.mock("../../lib/authFetch", () => ({ authFetch: (...args: unknown[]) => authFetch(...args) }));

const jobs = vi.hoisted(() => ({ allJobs: [] as Partial<UploadJob>[] }));
vi.mock("../../hooks/JobsContext", () => ({ useJobsOptional: () => jobs }));
const library = vi.hoisted(() => ({ documents: [] as Partial<UserDocument>[] }));
vi.mock("../../lib/documentsStore", () => ({ useDocuments: () => library }));

import ImportLinkField from "./ImportLinkField";
import type { UploadJob, UserDocument } from "../../types/library";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

function reply(status: number, body: unknown) {
  return Promise.resolve(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }));
}

async function submit(onUploadPdf?: () => void, onImported = vi.fn()) {
  await act(async () => {
    root!.render(
      <ImportLinkField collection="" initialValue="https://arxiv.org/abs/1512.03385" onImported={onImported} onUploadPdf={onUploadPdf} />,
    );
  });
  await act(async () => {
    host!.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  });
}

const button = (label: string) =>
  [...host!.querySelectorAll("button")].find((b) => b.textContent === label) as HTMLButtonElement | undefined;

beforeEach(() => {
  authFetch.mockReset();
  jobs.allJobs = [];
  library.documents = [];
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

describe("ImportLinkField", () => {
  it("says a paper is already in the library", async () => {
    authFetch.mockImplementation(() => reply(200, { is_duplicate: true, document_id: "d1" }));
    await submit();
    expect(host!.textContent).toContain("Already in your library.");
  });

  it("offers to add the paper without its PDF, or to upload it, when the licence can't be checked", async () => {
    const onUploadPdf = vi.fn();
    const onImported = vi.fn();
    authFetch.mockImplementation((url: string) => {
      if (url === "/api/user/import-from-url") {
        return reply(503, { code: "license_unchecked", doi: "10.48550/arXiv.1512.03385", error: "Couldn't check this paper's licence right now." });
      }
      return reply(201, { doc_id: "new-doc" });
    });
    await submit(onUploadPdf, onImported);
    expect(host!.textContent).toContain("add it now and attach the PDF later");

    act(() => button("Upload the PDF")!.click());
    expect(onUploadPdf).toHaveBeenCalledOnce();

    await act(async () => { button("Add without PDF")!.click(); });
    const [url, init] = authFetch.mock.calls.at(-1)!;
    expect(url).toBe("/api/user/add-reference");
    expect(JSON.parse(init.body)).toMatchObject({ doi: "10.48550/arXiv.1512.03385" });
    expect(onImported).toHaveBeenCalledOnce();
    expect(host!.textContent).toContain("Added without a PDF");
  });

  it("follows an accepted link to its title and where it was filed", async () => {
    authFetch.mockImplementation(() => reply(202, { job_id: "j1", doc_id: "d1" }));
    const show = async () => {
      await act(async () => { root!.render(<ImportLinkField collection="" onImported={() => {}} />); });
      return host!.querySelector(".import-link__job")!;
    };
    await submit();
    let row = await show();
    expect(row.textContent).toBe("https://arxiv.org/abs/1512.03385Importing…");
    expect(row.querySelector(".spinner")).not.toBeNull();

    // The paper is listed while its job is still saving: not done yet.
    jobs.allJobs = [{ id: "j1", stage: "saving", description: "Deep Residual Learning" }];
    library.documents = [{ id: "d1", description: "Deep Residual Learning", collections: ["Thesis/Vision"], collection: "Thesis/Vision" }];
    row = await show();
    expect(row.textContent).toContain("Deep Residual Learning");
    expect(row.querySelector(".spinner")).not.toBeNull();

    jobs.allJobs = [{ id: "j1", stage: "done", description: "Deep Residual Learning" }];
    row = await show();
    expect(row.textContent).toBe("Deep Residual LearningAdded to Thesis › Vision");
    expect(row.querySelector(".spinner")).toBeNull();
  });

  it("says why an accepted link did not import", async () => {
    authFetch.mockImplementation(() => reply(202, { job_id: "j1", doc_id: "d1" }));
    jobs.allJobs = [{ id: "j1", stage: "failed", error: "could not read pdf: password protected" }];
    await submit();
    expect(host!.querySelector(".import-link__job--failed")!.textContent).toContain("Couldn't import: PDF is password-protected");
  });
});
