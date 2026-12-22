// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import AdminTaxonomy from "./AdminTaxonomy";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const calls: string[] = [];

beforeEach(async () => {
  calls.length = 0;
  vi.stubGlobal("fetch", async (url: string | URL | Request, init?: RequestInit) => {
    const method = init?.method ?? "GET";
    if (method !== "GET") calls.push(`${method} ${String(url)}`);
    return new Response(JSON.stringify([{ id: 7, name: "Robotics", sort_order: 0 }]), { headers: { "Content-Type": "application/json" } });
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  await act(async () => root.render(<AdminTaxonomy />));
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

const button = (label: string) => document.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!;
const dialogButton = (label: string) => [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')].find((b) => b.textContent === label)!;

it("deletes a field only after the dialog is confirmed", async () => {
  await act(async () => button("Delete Robotics").click());
  expect(document.querySelector('[role="dialog"]')?.textContent).toContain("Robotics");
  await act(async () => dialogButton("Cancel").click());
  expect(document.querySelector('[role="dialog"]')).toBeNull();
  expect(calls).toEqual([]);

  await act(async () => button("Delete Robotics").click());
  await act(async () => dialogButton("Delete").click());
  expect(calls).toHaveLength(1);
  expect(calls[0]).toMatch(/^DELETE .*\/api\/admin\/taxonomy\/fields\/7$/);
});
