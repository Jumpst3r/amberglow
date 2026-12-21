import { describe, expect, it } from "vitest";
import { DIALOG_NOTICES, dialogNoticeCodeFor, isDialogNoticeCode } from "./dialogNotices";

describe("dialog notices", () => {
  it("knows only its own codes", () => {
    expect(isDialogNoticeCode("expired")).toBe(true);
    expect(isDialogNoticeCode("Your account was suspended, call +1 555")).toBe(false);
    expect(isDialogNoticeCode("toString")).toBe(false);
    expect(isDialogNoticeCode(null)).toBe(false);
  });

  it("maps a known error message to its code and anything else to the generic one", () => {
    expect(dialogNoticeCodeFor(new Error(DIALOG_NOTICES.offline))).toBe("offline");
    expect(dialogNoticeCodeFor(new Error("The request failed (HTTP 418)."))).toBe("failed");
    expect(dialogNoticeCodeFor("not an error")).toBe("failed");
  });
});
