// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import PdfLoadError from "./PdfLoadError";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

function mount(node: React.ReactNode) {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => { root!.render(node); });
  return host;
}

describe("PdfLoadError", () => {
  it("says a missing file is missing and links the publisher's copy", () => {
    const el = mount(<PdfLoadError failure="missing" doi="10.1000/xyz" onRetry={() => {}} />);
    expect(el.textContent).toContain("This paper's PDF is missing");
    expect(el.querySelector("a")?.getAttribute("href")).toBe("https://doi.org/10.1000/xyz");
  });

  it("gives any other failure a retry", () => {
    const onRetry = vi.fn();
    const el = mount(<PdfLoadError failure="failed" onRetry={onRetry} />);
    expect(el.textContent).toContain("Couldn't open this PDF");
    expect(el.querySelector("a")).toBeNull();
    act(() => { (el.querySelector("button") as HTMLButtonElement).click(); });
    expect(onRetry).toHaveBeenCalledTimes(1);
  });
});
