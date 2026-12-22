// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

vi.mock("./useAdminData", () => ({
  useAdminData: () => ({ data: null, error: null, loading: true, reload: () => {}, updatedAt: null }),
}));
vi.mock("../../ext", () => ({
  hasAdminAnalytics: () => true,
  hosted: { adminPages: [{ path: "quality", group: "Answers", after: "/console", nav: { to: "/console/quality", label: "Answer quality", icon: null }, element: <p>quality page</p> }] },
}));
vi.mock("../../hooks/usePendingApprovals", () => ({ usePendingApprovals: () => ({ attention: {} }) }));

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  window.matchMedia ??= (() => ({ matches: false, addEventListener: () => {}, removeEventListener: () => {} })) as never;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

function Url() {
  const l = useLocation();
  return <output>{l.pathname + l.search}</output>;
}
const url = () => host.querySelector("output")!.textContent;

async function open(path: string) {
  const { default: AdminConsole } = await import("../AdminConsole");
  act(() =>
    root.render(
      <MemoryRouter initialEntries={[path]}>
        <Url />
        <Routes>
          <Route path="/console/*" element={<AdminConsole />} />
        </Routes>
      </MemoryRouter>,
    ),
  );
}
const button = (label: string) => [...host.querySelectorAll("button")].find((b) => b.textContent === label)!;

it("switches Library health between its views and keeps the choice in the URL", async () => {
  await open("/console/library-health");
  expect(host.textContent).toContain("Complete metadata");
  act(() => button("Indexing & storage").click());
  expect(url()).toBe("/console/library-health?view=storage");
  expect(host.textContent).toContain("Stored PDFs");
  act(() => button("Metadata").click());
  expect(url()).toBe("/console/library-health");
});

it("sends the merged pages’ old addresses to their new view", async () => {
  await open("/console/chunks");
  expect(url()).toBe("/console/library-health?view=storage");
  expect(host.textContent).toContain("Stored PDFs");
});

it("sends the old retrieval address to the answer quality page", async () => {
  await open("/console/rag-metrics");
  expect(url()).toBe("/console/quality?view=retrieval&days=7");
  expect(host.textContent).toContain("quality page");
});
