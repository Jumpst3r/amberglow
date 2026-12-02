import { describe, expect, it } from "vitest";
import { conversationRouteKey } from "./conversationRouteKey";

describe("conversationRouteKey", () => {
  it("gives each new question its own key", () => {
    expect(conversationRouteKey("pending", "a", { kind: "pending", query: "q1" }))
      .not.toBe(conversationRouteKey("pending", "b", { kind: "pending", query: "q2" }));
  });
  it("keeps the streaming key when the answer settles on its saved URL", () => {
    const streaming = conversationRouteKey("pending", "a", { kind: "pending", query: "q" });
    const settled = conversationRouteKey("conv-1", "z", { id: "conv-1", streamKey: "a" });
    expect(settled).toBe(streaming);
  });
  it("keys saved chats by id", () => {
    expect(conversationRouteKey("c1", "x", null)).toBe("conv:c1");
    expect(conversationRouteKey("c2", "x", null)).not.toBe("conv:c1");
  });
});
