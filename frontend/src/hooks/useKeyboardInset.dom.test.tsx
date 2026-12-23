// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useKeyboardInset } from "./useKeyboardInset";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function Shell() {
  useKeyboardInset();
  return <textarea />;
}

describe("useKeyboardInset", () => {
  let root: Root;
  let host: HTMLElement;
  let viewport: EventTarget & { height: number; offsetTop: number };
  const inset = () => document.documentElement.style.getPropertyValue("--kb-inset");
  const move = (height: number, offsetTop = 0) => {
    Object.assign(viewport, { height, offsetTop });
    viewport.dispatchEvent(new Event("scroll"));
  };

  beforeEach(() => {
    viewport = Object.assign(new EventTarget(), { height: 800, offsetTop: 0 });
    vi.stubGlobal("visualViewport", viewport);
    vi.stubGlobal("innerHeight", 800);
    host = document.body.appendChild(document.createElement("div"));
    root = createRoot(host);
    act(() => root.render(<Shell />));
  });
  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.unstubAllGlobals();
  });

  it("leaves docked bars where they are when the viewport moves without a keyboard", () => {
    move(740);
    expect(inset()).toBe("0px");
    move(800, -30);
    expect(inset()).toBe("0px");
  });

  it("lifts them by the keyboard while a field has focus, and drops them after", async () => {
    host.querySelector("textarea")!.focus();
    move(500);
    expect(inset()).toBe("300px");
    move(500, -30);
    expect(inset()).toBe("300px");
    expect(document.documentElement.classList.contains("kb-open")).toBe(true);
    host.querySelector("textarea")!.blur();
    await vi.waitFor(() => expect(inset()).toBe("0px"));
    expect(document.documentElement.classList.contains("kb-open")).toBe(false);
  });
});
