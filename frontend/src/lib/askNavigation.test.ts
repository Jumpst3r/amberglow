import { describe, expect, it } from "vitest";
import { pendingConversationState } from "./askNavigation";

describe("pendingConversationState", () => {
  it("sends picked papers alongside own collections", () => {
    const s = pendingConversationState(" q ", ["ML"], true, ["a", "b"], "ML + 2 papers");
    expect(s).toMatchObject({ query: "q", collections: ["ML"], docIds: ["a", "b"], scopeLabel: "ML + 2 papers" });
  });

  it("routes a single paper to the paper-chat pipeline", () => {
    const s = pendingConversationState("q", [], false, ["a"], "Attention");
    expect(s).toMatchObject({ docId: "a", docTitle: "Attention" });
    expect(s.docIds).toBeUndefined();
  });

  it("addresses one shared collection by id and drops papers", () => {
    const s = pendingConversationState("q", ["shared:s1"], false, []);
    expect(s).toMatchObject({ collectionId: "s1", collections: undefined });
  });

});
