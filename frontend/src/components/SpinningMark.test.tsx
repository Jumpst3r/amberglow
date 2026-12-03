// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import SpinningMark from "./SpinningMark";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

function mount() {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(<SpinningMark />));
  return host.querySelector(".spinning-mark") as HTMLElement;
}

function click(el: HTMLElement, times: number) {
  for (let i = 0; i < times; i++) act(() => el.click());
}

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  vi.useRealTimers();
});

describe("SpinningMark", () => {
  it("spins on the fifth quick click, not before", () => {
    const mark = mount();
    click(mark, 4);
    expect(mark.classList.contains("spinning-mark--spin")).toBe(false);
    click(mark, 1);
    expect(mark.classList.contains("spinning-mark--spin")).toBe(true);
  });

  it("starts counting again after a pause", () => {
    vi.useFakeTimers();
    const mark = mount();
    click(mark, 4);
    vi.advanceTimersByTime(2000);
    click(mark, 1);
    expect(mark.classList.contains("spinning-mark--spin")).toBe(false);
  });
});
