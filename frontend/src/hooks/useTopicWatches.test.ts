import { describe, expect, it } from "vitest";
import { cleanWatchQuery, WATCH_QUERY_MAX } from "./useTopicWatches";

describe("cleanWatchQuery", () => {
  it("cleans a topic the way the server does", () => {
    expect(cleanWatchQuery('  "open-vocabulary   3D segmentation" ')).toBe("open-vocabulary 3D segmentation");
    expect(cleanWatchQuery("ab")).toBe("");
    expect(cleanWatchQuery("x".repeat(WATCH_QUERY_MAX + 1))).toBe("");
    expect(cleanWatchQuery("“scene graphs”")).toBe("scene graphs");
  });
});
