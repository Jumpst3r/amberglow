import { expect, it, vi } from "vitest";

vi.mock("../../ext", () => {
  const page = (path: string, group: string, after: string) => ({ path, group, after, nav: { to: `/console/${path}`, label: path, icon: null }, element: null });
  return {
    hosted: {
      adminPages: [page("uptime", "Monitor", "/console/ingest"), page("scores", "Answers", "/console"), page("speed", "Answers", "/console/scores"), page("stray", "Accounts", "/console/nowhere")],
    },
  };
});

it("places a deployment’s pages in the core groups or in groups of their own", async () => {
  const { adminNav } = await import("./adminNav");
  const nav = adminNav();
  expect(nav.map((g) => g.label)).toEqual(["Monitor", "Answers", "Accounts", "Library"]);
  const labels = (group: string) => nav.find((g) => g.label === group)!.items.map((i) => i.label);
  expect(labels("Monitor")).toEqual(["Overview", "Ingest & failed jobs", "uptime"]);
  expect(labels("Answers")).toEqual(["scores", "speed"]);
  expect(labels("Accounts")).toEqual(["Users", "Action log", "stray"]);
});
