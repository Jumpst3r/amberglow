// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";

// The note never arrives: the tab must still show where the editor will be.
vi.mock("../../lib/authFetch", () => ({ authFetch: () => new Promise(() => {}) }));

import DocPaneNotes from "./DocPaneNotes";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

function mount(canWrite: boolean) {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => { root!.render(<DocPaneNotes docId="d1" canWrite={canWrite} />); });
  return host;
}

describe("DocPaneNotes while loading", () => {
  it("shows the toolbar band and a placeholder, not a blank tab", () => {
    const el = mount(true);
    expect(el.querySelector(".notes-skeleton")).toBeTruthy();
    expect(el.querySelector(".notes-skeleton__toolbar")).toBeTruthy();
    expect(el.textContent).toContain("Loading notes…");
  });

  it("leaves the toolbar out for a reader who cannot write", () => {
    const el = mount(false);
    expect(el.querySelector(".notes-skeleton")).toBeTruthy();
    expect(el.querySelector(".notes-skeleton__toolbar")).toBeNull();
  });
});
