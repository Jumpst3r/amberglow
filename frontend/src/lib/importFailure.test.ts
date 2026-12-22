import { describe, expect, it } from "vitest";
import { canRetryImport, canRetryUpload } from "./importFailure";

describe("canRetryImport", () => {
  it("is false when the file itself is the problem", () => {
    for (const error of [
      "PDF appears to be scanned or image-only; OCR is not supported",
      "This PDF has no selectable text",
      "no text could be read from this PDF",
      "this PDF couldn't be read; the file may be damaged or not a real PDF",
      "only PDF files are accepted",
      "could not read pdf: password protected",
      "file exceeds maximum allowed size (200 MB)",
      "this file is too large",
      "this paper already has a PDF",
    ]) expect(canRetryImport(error), error).toBe(false);
  });

  it("is true for a passing failure, an unknown one, and a full library", () => {
    for (const error of [
      undefined,
      "the PDF could not be checked right now; please try again shortly",
      "upstream returned 503",
      "Your storage is full: this file is too large for the 2 MB left",
    ]) expect(canRetryImport(error), String(error)).toBe(true);
  });
});

describe("canRetryUpload", () => {
  it("goes by the status whatever the wording", () => {
    expect(canRetryUpload(422, { error: "We couldn't find anything to read here" })).toBe(false);
    expect(canRetryUpload(400, { error: "nope" })).toBe(false);
    expect(canRetryUpload(413)).toBe(false);
    expect(canRetryUpload(403)).toBe(false);
    expect(canRetryUpload(503, { error: "try again shortly" })).toBe(true);
    expect(canRetryUpload(429)).toBe(true);
    expect(canRetryUpload(404, { error: "token not found or already used" })).toBe(true);
  });

  it("offers a retry once there can be room again", () => {
    expect(canRetryUpload(413, { code: "storage_limit_exceeded" })).toBe(true);
    expect(canRetryUpload(413, { code: "document_limit_exceeded" })).toBe(true);
  });

  it("does not offer one for a locked PDF reported as a server error", () => {
    expect(canRetryUpload(500, { error: "could not read pdf: password protected" })).toBe(false);
  });
});
