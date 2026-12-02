import { beforeEach, describe, expect, it } from "vitest";
import {
  buildReport,
  describeError,
  noteServerError,
  recentServerErrorRef,
  resetErrorReportingForTests,
  shouldSend,
} from "./errorReporting";

beforeEach(() => resetErrorReportingForTests());

describe("describeError", () => {
  it("keeps name, message and stack of an Error", () => {
    const e = new TypeError("x is undefined");
    const d = describeError(e);
    expect(d.message).toBe("TypeError: x is undefined");
    expect(d.stack).toBeDefined();
  });

  it("stringifies non-errors", () => {
    expect(describeError("boom").message).toBe("boom");
    expect(describeError({ code: 7 }).message).toBe('{"code":7}');
  });
});

describe("server error reference", () => {
  it("attaches a recent failed request id and forgets it after a minute", () => {
    noteServerError("req-1", 502, 1_000);
    expect(recentServerErrorRef(30_000)?.requestId).toBe("req-1");
    expect(buildReport("render", new Error("x"), {}, 30_000).request_id).toBe("req-1");
    expect(recentServerErrorRef(70_000)).toBeNull();
  });

  it("ignores responses without an id", () => {
    noteServerError(null, 500, 1_000);
    expect(recentServerErrorRef(1_000)).toBeNull();
  });
});

describe("shouldSend", () => {
  it("de-duplicates the same error within a minute", () => {
    const r = buildReport("error", new Error("same"));
    expect(shouldSend(r, 0)).toBe(true);
    expect(shouldSend(r, 10_000)).toBe(false);
    expect(shouldSend(r, 61_000)).toBe(true);
  });

  it("caps reports per page load", () => {
    let sent = 0;
    for (let i = 0; i < 50; i++) {
      if (shouldSend(buildReport("error", new Error(`e${i}`)), 0)) sent++;
    }
    expect(sent).toBe(10);
  });

  it("truncates long messages", () => {
    const r = buildReport("error", "x".repeat(5000));
    expect(r.message.length).toBe(1000);
  });
});
