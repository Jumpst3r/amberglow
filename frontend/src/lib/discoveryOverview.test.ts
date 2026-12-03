import { beforeEach, describe, expect, it, vi } from "vitest";

const net = vi.hoisted(() => ({ fetch: vi.fn() }));
vi.mock("./authFetch", () => ({ authFetch: net.fetch }));

import {
  dropOverviewPaper, getDiscoveryOverview, loadDiscoveryOverview, noteCollectionOpened, resetDiscoveryOverview,
  restoreOverviewPaper, type DiscoveryOverview,
} from "./discoveryOverview";
import type { DiscoveryItem } from "./discovery";

const paper = (doi: string, isNew: boolean) => ({ doi, title: doi, is_new: isNew } as DiscoveryItem);
const BODY: DiscoveryOverview = {
  collections: [
    { name: "Robotics", total: 10, new_count: 2, items: [paper("10/a", true), paper("10/b", true), paper("10/c", false)] },
    { name: "Vision", total: 4, new_count: 1, items: [paper("10/v", true)] },
  ],
  new_total: 3,
  more: 0,
};

describe("the Discover front page's shared copy", () => {
  beforeEach(async () => {
    resetDiscoveryOverview();
    net.fetch.mockReset();
    net.fetch.mockResolvedValue({ ok: true, status: 200, json: async () => structuredClone(BODY) });
    await loadDiscoveryOverview();
  });

  it("loads the overview", () => {
    expect(net.fetch).toHaveBeenCalledWith("/api/user/discovery-overview", expect.anything());
    expect(getDiscoveryOverview().data?.new_total).toBe(3);
  });

  it("clears a collection's new papers once its feed is opened", () => {
    noteCollectionOpened("Robotics");
    const d = getDiscoveryOverview().data!;
    expect(d.collections[0].new_count).toBe(0);
    expect(d.collections[0].items.every((it) => !it.is_new)).toBe(true);
    expect(d.collections[1].new_count).toBe(1);
    expect(d.new_total).toBe(1);
  });

  it("drops an answered paper and puts it back where it was", () => {
    dropOverviewPaper("Robotics", "10/B");
    let r = getDiscoveryOverview().data!.collections[0];
    expect(r.items.map((it) => it.doi)).toEqual(["10/a", "10/c"]);
    expect(r.total).toBe(9);
    expect(r.new_count).toBe(1);
    expect(getDiscoveryOverview().data!.new_total).toBe(2);

    restoreOverviewPaper("Robotics", paper("10/b", true), 1);
    r = getDiscoveryOverview().data!.collections[0];
    expect(r.items.map((it) => it.doi)).toEqual(["10/a", "10/b", "10/c"]);
    expect(r.total).toBe(10);
    expect(r.new_count).toBe(2);
  });

  it("keeps the last copy and reports an error when the server fails", async () => {
    net.fetch.mockResolvedValue({ ok: false, status: 500, json: async () => ({}) });
    await loadDiscoveryOverview();
    expect(getDiscoveryOverview().error).toMatch(/Couldn't load/);
    expect(getDiscoveryOverview().data?.new_total).toBe(3);
  });
});
