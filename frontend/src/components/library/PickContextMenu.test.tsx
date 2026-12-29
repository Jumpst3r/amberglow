// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import PickContextMenu from "./PickContextMenu";
import type { LibraryPick } from "../../lib/libraryPicks";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
window.matchMedia ??= (() => ({ matches: false, addEventListener() {}, removeEventListener() {} })) as unknown as typeof window.matchMedia;

let root: Root | null = null;
afterEach(() => { act(() => root?.unmount()); root = null; });

const pick = (collection: string) => ({ doi: "10.1/a", title: "A", collection }) as LibraryPick;

function open(props: { pick?: LibraryPick; shelf?: string }) {
  const onExclude = vi.fn();
  const noop = () => {};
  root = createRoot(document.createElement("div"));
  act(() => root!.render(
    <PickContextMenu {...props} position={{ x: 0, y: 0 }} onClose={noop} onOpen={noop} onAdd={noop}
      onDismiss={noop} onOpenInDiscover={noop} onExclude={onExclude} onHideStrip={noop} />,
  ));
  const item = [...document.querySelectorAll<HTMLElement>("[role=menuitem]")].find((b) => b.textContent?.includes("Do not show"));
  return { item, onExclude };
}

describe("taking a collection out of discovery", () => {
  it("is about the open collection, from the strip's own menu", () => {
    const { item, onExclude } = open({ shelf: "ML/Robustness" });
    expect(item?.textContent?.trim()).toBe("Do not show discovery picks for this collection");
    act(() => item!.click());
    expect(onExclude).toHaveBeenCalledWith("ML/Robustness");
  });

  it("names the pick's collection on All papers", () => {
    const { item, onExclude } = open({ pick: pick("ML/Robustness") });
    expect(item?.textContent?.trim()).toBe("Do not show discovery picks for Robustness");
    act(() => item!.click());
    expect(onExclude).toHaveBeenCalledWith("ML/Robustness");
  });

  it("is not offered where no collection is meant", () => {
    expect(open({}).item).toBeUndefined();
    act(() => root?.unmount());
    expect(open({ pick: pick("") }).item).toBeUndefined();
  });
});
