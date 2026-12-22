// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import type { ActivePdf } from "../../types/conversation";
import type { PdfViewerProps } from "../pdf/types";

/*
 * The source pane keeps one viewer per paper: a citation of another passage
 * in the open paper is handed to the same viewer (which moves itself there),
 * and only another paper gets a new one.
 */

const viewer = { mounts: 0, unmounts: 0, props: [] as PdfViewerProps[] };

vi.mock("../PdfViewer", async () => {
  const { useEffect } = await import("react");
  return {
    default: function PdfViewer(props: PdfViewerProps) {
      viewer.props.push(props);
      useEffect(() => {
        viewer.mounts++;
        return () => { viewer.unmounts++; };
      }, []);
      return <div data-testid="viewer" data-doc={props.docId} />;
    },
  };
});
vi.mock("../../lib/authFetch", () => ({ authFetch: () => Promise.resolve(new Response("", { status: 404 })) }));
vi.mock("../../lib/docMetadataCache", () => ({ fetchDocMetadata: () => Promise.resolve({}) }));
vi.mock("../../lib/highlights", () => ({ fetchHighlights: () => Promise.resolve([]) }));
vi.mock("../../lib/csl", () => ({ preloadCitationEngine: () => {} }));
vi.mock("../library/CitePopover", () => ({ default: () => null }));
vi.mock("../library/DocAiSummary", () => ({ default: () => null }));
vi.mock("../library/DocPaneNotes", () => ({ default: () => null }));
vi.mock("../DocPaneHighlights", () => ({ default: () => null }));

const { default: SourcePane } = await import("./SourcePane");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
  viewer.mounts = 0;
  viewer.unmounts = 0;
  viewer.props = [];
});

/** Rendered the way ConversationPage renders it: keyed by the paper. */
async function show(pdf: ActivePdf) {
  if (!root) {
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  }
  await act(async () => { root!.render(<SourcePane key={pdf.docId} activePdf={pdf} />); });
  await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
}

describe("SourcePane citation navigation", () => {
  it("hands another passage of the open paper to the same viewer", async () => {
    await show({ docId: "d1", page: 2, highlightText: "first passage", request: 1 });
    expect(viewer.mounts).toBe(1);

    await show({ docId: "d1", page: 5, highlightText: "second passage", request: 2 });
    expect(viewer.mounts).toBe(1);
    expect(viewer.unmounts).toBe(0);
    expect(viewer.props.at(-1)).toMatchObject({ docId: "d1", highlightText: "second passage", highlightPage: 5, highlightRequest: 2 });

    // The same passage clicked again: still the same viewer, with a new request.
    await show({ docId: "d1", page: 5, highlightText: "second passage", request: 3 });
    expect(viewer.mounts).toBe(1);
    expect(viewer.props.at(-1)).toMatchObject({ highlightRequest: 3 });
  });

  it("opens another paper in a new viewer", async () => {
    await show({ docId: "d1", page: 2, highlightText: "first passage", request: 1 });
    await show({ docId: "d2", page: 1, highlightText: "elsewhere", request: 2 });
    expect(viewer.mounts).toBe(2);
    expect(viewer.unmounts).toBe(1);
    expect(host!.querySelector("[data-testid=viewer]")!.getAttribute("data-doc")).toBe("d2");
  });
});
