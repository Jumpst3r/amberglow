import { describe, expect, it } from "vitest";
import { describeNotification, matchesFilter, notificationLabel, notificationLink, notificationSource, type Notification } from "./notifications";

describe("followed-author notifications", () => {
  const n = {
    action: "discovery_authors",
    detail: { author: "Ada Lovelace", title: "Notes on the Engine", count: "3" },
  } as unknown as Notification;

  it("names the author and the paper", () => {
    expect(notificationLabel("discovery_authors", n.detail)).toBe('Ada Lovelace: "Notes on the Engine" and 2 more');
    expect(notificationLabel("discovery_authors", {})).toBe("An author you follow has a new paper");
  });

  it("opens the watching page on that author's papers", () => {
    const withId = { ...n, detail: { ...n.detail, author_id: "A5023888391" } } as unknown as Notification;
    expect(notificationLink(withId)).toBe("/library/watches?author=A5023888391");
    // An entry from before the page existed names no profile.
    expect(notificationLink(n)).toBe("/library/watches");
  });
});

describe("topic-watch notifications", () => {
  const n = {
    action: "discovery_watch",
    detail: { query: "scene graphs", title: "Open-Vocabulary Scene Graphs", count: "2", collection: "Thesis/3D" },
  } as unknown as Notification;

  it("names the watch and the paper", () => {
    expect(notificationLabel("discovery_watch", n.detail)).toBe('New for “scene graphs”: "Open-Vocabulary Scene Graphs" and 1 more');
    expect(notificationLabel("discovery_watch", {})).toBe("New for a topic you watch");
  });

  it("opens the watching page on that topic's papers", () => {
    const withId = { ...n, detail: { ...n.detail, watch_id: "12" } } as unknown as Notification;
    expect(notificationLink(withId)).toBe("/library/watches?topic=12");
    expect(notificationLink(n)).toBe("/library/watches");
  });

  it("still sends top picks to their collection's feed", () => {
    const picks = { action: "discovery_picks", detail: { collection: "" } } as unknown as Notification;
    expect(notificationLink(picks)).toBe("/library/citations?collection=");
  });
});

describe("notifications that name papers", () => {
  const entry = (action: string, detail: Record<string, unknown>) => ({ action, detail }) as unknown as Notification;

  it("open the first paper they name in the detail pane", () => {
    const dois = ["10.1000/abc", "10.1000/def"];
    expect(notificationLink(entry("discovery_watch", { watch_id: "12", dois })))
      .toBe("/library/watches?topic=12&open=10.1000%2Fabc");
    expect(notificationLink(entry("discovery_authors", { author_id: "A5023888391", dois })))
      .toBe("/library/watches?author=A5023888391&open=10.1000%2Fabc");
    expect(notificationLink(entry("discovery_picks", { collection: "Thesis/3D", dois })))
      .toBe("/library/citations?collection=Thesis%2F3D&open=10.1000%2Fabc");
  });

  it("open the page alone when the entry names no usable DOI", () => {
    expect(notificationLink(entry("discovery_watch", { watch_id: "12", dois: [] }))).toBe("/library/watches?topic=12");
    expect(notificationLink(entry("discovery_watch", { watch_id: "12", dois: "10.1000/abc" }))).toBe("/library/watches?topic=12");
    expect(notificationLink(entry("discovery_picks", { collection: "", dois: ["", "  "] }))).toBe("/library/citations?collection=");
  });
});

describe("inbox entry view", () => {
  const base = { id: "1", collection_id: "", collection_name: "", user_id: "", user_name: "", user_avatar: "", created_at: "", unread: false };

  it("files watch hits and followed authors under Watching", () => {
    const v = describeNotification({ ...base, action: "discovery_watch", detail: { query: "scene graphs", title: "Open-Vocabulary Scene Graphs", count: "3" } });
    expect(v).toMatchObject({ source: "watching", glyph: "topic", context: "Topic: scene graphs", headline: "Open-Vocabulary Scene Graphs", isTitle: true, detail: "+2 more papers" });
    const a = describeNotification({ ...base, action: "discovery_authors", detail: { author: "Ada Lovelace", title: "Notes", count: "1" } });
    expect(a).toMatchObject({ source: "watching", glyph: "author", context: "Author: Ada Lovelace", detail: "" });
  });

  it("files top picks under Discovery", () => {
    const v = describeNotification({ ...base, action: "discovery_picks", detail: { title: "A Pick", count: "2", collection: "" } });
    expect(v).toMatchObject({ source: "discovery", context: "Top pick for Unfiled", detail: "+1 more paper" });
  });

  it("names who did what in a shared collection", () => {
    const v = describeNotification({ ...base, user_name: "Sam", collection_name: "Lab", action: "document_added", detail: { document_name: "Paper X" } });
    expect(v).toMatchObject({ source: "library", context: "Lab", headline: "Sam added a paper", detail: "Paper X" });
  });

  it("groups everything but Watching and Discovery as activity", () => {
    expect(matchesFilter(notificationSource("paper_retracted"), "activity")).toBe(true);
    expect(matchesFilter(notificationSource("note_added"), "activity")).toBe(true);
    expect(matchesFilter(notificationSource("discovery_watch"), "activity")).toBe(false);
    expect(matchesFilter(notificationSource("discovery_picks"), "discovery")).toBe(true);
  });
});

describe("new-account notifications", () => {
  const n = { action: "signup_joined", detail: { user_id: "u#ada", user_name: "Ada Lovelace" } } as unknown as Notification;

  it("name the account and open it in the console", () => {
    expect(notificationLabel("signup_joined", n.detail)).toBe("Ada Lovelace created an account");
    expect(notificationLink(n)).toBe("/console/users?user=u%23ada");
    expect(notificationSource("signup_joined")).toBe("account");
    expect(describeNotification(n).headline).toBe("Ada Lovelace created an account");
  });

  it("never show the internal id when no name came with it", () => {
    const bare = { action: "signup_waiting", detail: { user_id: "u_0example0id00" } } as unknown as Notification;
    expect(notificationLabel("signup_waiting", bare.detail)).toBe("Someone is waiting for approval");
    expect(describeNotification(bare).headline).not.toContain("u_0example0id00");
    const overdue = { action: "signup_overdue", detail: { user_id: "u_x", minutes: "30" } } as unknown as Notification;
    expect(describeNotification(overdue).headline).toBe("A sign-up is still waiting");
  });
});
