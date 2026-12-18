// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import WatchCollectionPicker from "./WatchCollectionPicker";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

function mount(props: Partial<Parameters<typeof WatchCollectionPicker>[0]> = {}) {
  const onChange = vi.fn();
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(
    <WatchCollectionPicker
      value="Robotics"
      options={["Old shelf", "Robotics", "Robotics/Grasping", ""]}
      present={["Robotics", "Robotics/Grasping", ""]}
      onChange={onChange}
      labelledBy="lbl"
      {...props}
    />,
  ));
  const trigger = host.querySelector<HTMLButtonElement>(".watch-picker__trigger")!;
  return { onChange, trigger };
}

describe("WatchCollectionPicker", () => {
  it("lists the collections in the app's listbox and picks one", () => {
    const { onChange, trigger } = mount();
    expect(trigger.textContent).toContain("Robotics");
    expect(host!.querySelector('[role="listbox"]')).toBeNull();

    act(() => trigger.click());
    const options = [...host!.querySelectorAll<HTMLElement>('[role="option"]')];
    expect(options.map((o) => o.textContent)).toEqual([
      "Old shelf (no longer in your library)",
      "Robotics",
      "Robotics / Grasping",
      "Unfiled papers",
    ]);
    expect(options[1].getAttribute("aria-selected")).toBe("true");
    expect(document.activeElement).toBe(options[1]);

    act(() => options[2].click());
    expect(onChange).toHaveBeenCalledWith("Robotics/Grasping");
    expect(host!.querySelector('[role="listbox"]')).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it("closes on Escape without letting the dialog behind close too", () => {
    const { trigger } = mount();
    const dialogEscape = vi.fn();
    window.addEventListener("keydown", dialogEscape);
    act(() => trigger.click());
    act(() => { document.activeElement!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); });
    window.removeEventListener("keydown", dialogEscape);
    expect(host!.querySelector('[role="listbox"]')).toBeNull();
    expect(dialogEscape).not.toHaveBeenCalled();
  });

  it("marks a collection that has left the library", () => {
    const { trigger } = mount({ value: "Old shelf" });
    expect(trigger.textContent).toContain("no longer in your library");
  });
});
