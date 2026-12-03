import { describe, expect, it } from "vitest";
import { retractionBadge, retractionFact, retractionTitle } from "./retraction";
import { notificationLabel, notificationLink } from "./notifications";

describe("retraction labels", () => {
  it("names each notice on a card", () => {
    expect(retractionBadge("retraction")).toBe("Retracted");
    expect(retractionBadge("withdrawal")).toBe("Withdrawn");
    expect(retractionBadge("expression_of_concern")).toBe("Concern");
    expect(retractionBadge("something_new")).toBe("Notice");
  });

  it("states the notice and its year in the facts line", () => {
    expect(retractionFact({ status: "retraction", date: "2020-06-04" })).toBe("Retracted 2020");
    expect(retractionFact({ status: "expression_of_concern" })).toBe("Expression of concern");
    expect(retractionTitle({ status: "retraction", date: "2020", source: "retraction-watch" }))
      .toBe("Retracted 2020, reported by Retraction Watch");
  });
});

describe("retraction notifications", () => {
  it("names the paper and what happened, and opens it", () => {
    const detail = { document_id: "abc", document_name: "A Paper", status: "retraction" };
    expect(notificationLabel("paper_retracted", detail)).toBe('"A Paper" has been retracted');
    expect(notificationLabel("paper_retracted", {})).toBe("A paper in your library has a publisher notice");
    expect(notificationLink({
      id: "1", collection_id: "", collection_name: "", user_id: "", user_name: "", user_avatar: "",
      action: "paper_retracted", detail, created_at: "", unread: true,
    })).toBe("/library?doc=abc");
  });
});
