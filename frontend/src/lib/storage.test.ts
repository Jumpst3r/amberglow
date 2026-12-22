import { describe, it, expect } from "vitest";
import { formatBytes, fillPercent, slicePercent, storageLevel, type StorageUsage } from "./storage";

const GB = 1024 * 1024 * 1024;

function usage(partial: Partial<StorageUsage>): StorageUsage {
  const used = partial.used_bytes ?? 0;
  const limit = partial.limit_bytes ?? GB;
  return {
    used_bytes: used,
    library_bytes: used,
    trash_bytes: 0,
    pending_bytes: 0,
    limit_bytes: limit,
    remaining_bytes: Math.max(0, limit - used),
    document_count: 0,
    percent_used: limit ? (used / limit) * 100 : 0,
    ...partial,
  };
}

describe("formatBytes", () => {
  // The same rendering as the server's db.FormatBytes, so the meter and the
  // message a refused upload comes back with agree.
  it("renders the units a disk is read in", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(1024)).toBe("1.0 KB");
    expect(formatBytes(5 * 1024 * 1024)).toBe("5.0 MB");
    expect(formatBytes(20 * 1024)).toBe("20 KB");
    expect(formatBytes(GB)).toBe("1.0 GB");
    expect(formatBytes(1.5 * GB)).toBe("1.5 GB");
  });

  it("does not render a negative or unknown size", () => {
    expect(formatBytes(-1)).toBe("0 B");
    expect(formatBytes(NaN)).toBe("0 B");
  });
});

describe("fillPercent", () => {
  it("is the share of the limit in use", () => {
    expect(fillPercent(usage({ used_bytes: GB / 4 }))).toBe(25);
  });

  // A limit lowered under an existing library puts an account over it. The bar
  // fills rather than running off the end of its track.
  it("clamps a library that is over its limit", () => {
    expect(fillPercent(usage({ used_bytes: 3 * GB }))).toBe(100);
  });

  it("survives a missing limit", () => {
    expect(fillPercent(usage({ used_bytes: GB, limit_bytes: 0 }))).toBe(0);
  });
});

describe("storageLevel", () => {
  it("says nothing until four fifths of the limit are gone", () => {
    expect(storageLevel(usage({ used_bytes: GB / 2 }))).toBe("ok");
    expect(storageLevel(usage({ used_bytes: 0.79 * GB }))).toBe("ok");
  });

  it("warns from four fifths", () => {
    expect(storageLevel(usage({ used_bytes: 0.8 * GB }))).toBe("warning");
    expect(storageLevel(usage({ used_bytes: 0.99 * GB }))).toBe("warning");
  });

  // Full is what stops an upload, so it is the state the meter has to name
  // exactly — not "nearly".
  it("is full once nothing is left", () => {
    expect(storageLevel(usage({ used_bytes: GB }))).toBe("full");
    expect(storageLevel(usage({ used_bytes: 2 * GB }))).toBe("full");
  });

  // A single-user install has no limit: remaining_bytes reads 0 there.
  it("is never full without a limit", () => {
    expect(storageLevel(usage({ used_bytes: 5 * GB, limit_bytes: 0 }))).toBe("ok");
  });
});

describe("slicePercent", () => {
  it("draws no slice for a few hundred bytes of notes", () => {
    expect(slicePercent(594, usage({ limit_bytes: GB }))).toBe(0);
    expect(slicePercent(0, usage({ limit_bytes: GB }))).toBe(0);
  });

  it("keeps a small slice wide enough to see, and a real one to scale", () => {
    expect(slicePercent(0.005 * GB, usage({ limit_bytes: GB }))).toBe(1);
    expect(slicePercent(0.25 * GB, usage({ limit_bytes: GB }))).toBe(25);
    expect(slicePercent(3 * GB, usage({ limit_bytes: GB }))).toBe(100);
  });

  it("measures against what is used when there is no limit", () => {
    expect(slicePercent(GB, usage({ used_bytes: 2 * GB, limit_bytes: 0 }))).toBe(50);
    expect(slicePercent(0, usage({ used_bytes: 0, limit_bytes: 0 }))).toBe(0);
  });
});
