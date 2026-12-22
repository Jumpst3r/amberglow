// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";

const reply = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

vi.mock("../lib/authFetch", () => ({ authFetch: async () => reply(200, { mode: "on" }) }));
const upload = vi.fn();
vi.mock("../lib/rateLimitedFetch", () => ({ rateLimitedFetch: (url: string, init: RequestInit) => upload(url, init) }));

import UploadPage from "./UploadPage";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root;
let host: HTMLDivElement;

async function open(files?: File[]) {
  await act(async () => {
    root.render(
      <MemoryRouter>
        <UploadPage documents={[]} collections={["Robotics", "Thesis"]} onDocumentsChange={() => {}} onCollectionsChange={() => {}} />
      </MemoryRouter>,
    );
  });
  if (!files) return;
  const input = host.querySelector<HTMLInputElement>("input[type=file]")!;
  Object.defineProperty(input, "files", { value: files });
  await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
}

const button = (label: string) => [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(label));
const row = () => host.querySelector(".upload-v2__frow")!;

beforeEach(() => {
  upload.mockReset();
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("UploadPage", () => {
  it("does not offer Auto for a library import, and brings it back for PDFs", async () => {
    await open();
    const picker = () => host.querySelector(".upload-picker__value")!.textContent;
    expect(picker()).toContain("Auto");
    act(() => button("Import from Zotero")!.click());
    expect(picker()).toBe("No collection");
    expect(host.querySelector(".upload-v2__dest")!.textContent).toContain("main library");
    expect(host.textContent).not.toContain("fits best");
    act(() => button("Add PDFs instead")!.click());
    expect(picker()).toContain("Auto");
  });

  it("says where a paper Auto could not place went", async () => {
    upload.mockImplementation(async (url: string) =>
      reply(200, url.endsWith("extract-metadata") ? { token: "t", description: "A paper" } : { job_id: "j" }));
    await open([new File(["x"], "a.pdf", { type: "application/pdf" })]);
    expect(row().textContent).toContain("Added");
    expect(row().textContent).toContain("Main library, no close match");
  });

  it("offers Retry for a passing failure, not for a file that cannot be read", async () => {
    upload.mockImplementation(async () => reply(503, { error: "try again shortly" }));
    await open([new File(["x"], "a.pdf", { type: "application/pdf" })]);
    expect(button("Retry")).toBeDefined();
    upload.mockImplementation(async () => reply(422, { error: "PDF appears to be scanned or image-only" }));
    await act(async () => { button("Retry")!.click(); });
    expect(row().textContent).toContain("Failed");
    expect(button("Retry")).toBeUndefined();
  });
});
