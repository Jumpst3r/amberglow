// @vitest-environment jsdom
import { act, useState, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmDialog, Delta, Drawer, SimpleTable } from "./ui";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const render = (node: ReactNode) => act(() => root.render(node));
const button = (label: string) => [...document.querySelectorAll("button")].find((b) => b.textContent === label)!;
const press = (key: string) => act(() => void document.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true })));

describe("Delta", () => {
  it("leaves the percentage out when the earlier count is tiny", () => {
    render(<Delta change={3} sample={1} was="1 last week" />);
    expect(host.textContent).toContain("1 last week");
    expect(host.textContent).not.toContain("%");
  });

  it("says so when nothing changed", () => {
    render(<Delta change={0} sample={50} suffix="vs last week" />);
    expect(host.textContent).toBe("No change vs last week");
  });
});

describe("SimpleTable", () => {
  const rows = (n: number) => Array.from({ length: n }, (_, i) => [`row ${i}`]);

  it("shows the first rows and the rest on request", () => {
    render(<SimpleTable head={[{ label: "Name" }]} rows={rows(20)} limit={10} />);
    expect(host.querySelectorAll("tbody tr")).toHaveLength(10);
    act(() => button("Show all 20").click());
    expect(host.querySelectorAll("tbody tr")).toHaveLength(20);
  });

  it("doesn’t hide just a row or two", () => {
    render(<SimpleTable head={[{ label: "Name" }]} rows={rows(12)} limit={10} />);
    expect(host.querySelectorAll("tbody tr")).toHaveLength(12);
    expect(host.querySelector("button")).toBeNull();
  });
});

describe("a confirmation over a side sheet", () => {
  function Sheet({ onClose, onConfirm }: { onClose: () => void; onConfirm: () => void }) {
    const [asking, setAsking] = useState(false);
    return (
      <Drawer title="Account" onClose={onClose}>
        <button type="button" onClick={() => setAsking(true)}>
          Suspend…
        </button>
        {asking && (
          <ConfirmDialog title="Suspend account?" confirmLabel="Suspend" onCancel={() => setAsking(false)} onConfirm={onConfirm}>
            <p>They lose access.</p>
          </ConfirmDialog>
        )}
      </Drawer>
    );
  }

  it("closes one layer per Escape", () => {
    const onClose = vi.fn();
    render(<Sheet onClose={onClose} onConfirm={() => {}} />);
    act(() => button("Suspend…").click());
    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(2);
    press("Escape");
    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(1);
    expect(onClose).not.toHaveBeenCalled();
    press("Escape");
    expect(onClose).toHaveBeenCalledOnce();
  });

  it("acts only once confirmed", () => {
    const onConfirm = vi.fn();
    render(<Sheet onClose={() => {}} onConfirm={onConfirm} />);
    act(() => button("Suspend…").click());
    expect(onConfirm).not.toHaveBeenCalled();
    act(() => button("Suspend").click());
    expect(onConfirm).toHaveBeenCalledOnce();
  });
});
