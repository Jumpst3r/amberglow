// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import CitePopover from "./CitePopover";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

beforeAll(() => {
  if (!window.matchMedia) {
    window.matchMedia = ((query: string) => ({
      matches: false, media: query, onchange: null,
      addListener: () => {}, removeListener: () => {},
      addEventListener: () => {}, removeEventListener: () => {}, dispatchEvent: () => false,
    })) as unknown as typeof window.matchMedia;
  }
});

let root: Root | null = null;
let host: HTMLDivElement | null = null;
let outsideListener: ((e: KeyboardEvent) => void) | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  if (outsideListener) document.removeEventListener("keydown", outsideListener);
  root = null;
  host = null;
  outsideListener = null;
});

function mount() {
  const onClose = vi.fn();
  // Stands for the paper pane and the library page, which close the paper
  // on an Escape that reaches `document`.
  const pageEscape = vi.fn();
  outsideListener = (e: KeyboardEvent) => { if (e.key === "Escape") pageEscape(); };
  document.addEventListener("keydown", outsideListener);
  host = document.createElement("div");
  document.body.appendChild(host);
  const button = document.createElement("button");
  host.appendChild(button);
  const mountPoint = document.createElement("div");
  host.appendChild(mountPoint);
  root = createRoot(mountPoint);
  act(() => {
    root!.render(<CitePopover bibtex="" loading bibUrl="/api/user/documents/d1/bib" onClose={onClose} />);
  });
  return { onClose, pageEscape, button };
}

describe("CitePopover Escape", () => {
  it("closes the popover but not what is under it when focus is outside", () => {
    const { onClose, pageEscape, button } = mount();
    button.focus();
    act(() => { button.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); });
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(pageEscape).not.toHaveBeenCalled();
  });

  it("closes the popover but not what is under it when focus is inside", () => {
    const { onClose, pageEscape } = mount();
    const inside = host!.querySelector(".cite-popover button") as HTMLElement;
    expect(inside).toBeTruthy();
    act(() => { inside.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); });
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(pageEscape).not.toHaveBeenCalled();
  });
});
