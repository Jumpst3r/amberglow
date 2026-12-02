// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { LEGACY_PRODUCTION_ORIGIN, PRODUCTION_ADDIN_ID, PRODUCTION_ORIGIN, addinIdFor, manifestIdFor, wordManifest } from "./manifest";

// The manifest submitted to the store, served at /addins/word/manifest.xml.
// Regenerate with `npx vitest run -u src/addins/manifest.test.ts` after changing manifest.ts.
const STATIC_MANIFEST = "../../public/addins/word/manifest.xml";

function parse(xml: string) {
  const doc = new DOMParser().parseFromString(xml, "application/xml");
  expect(doc.getElementsByTagName("parsererror")).toHaveLength(0);
  return doc;
}

describe("wordManifest", () => {
  it("is well-formed XML pointing every URL at the instance", async () => {
    const origin = "https://papers.example.org";
    const xml = wordManifest(origin, await addinIdFor(origin));
    const doc = parse(xml);
    expect(doc.getElementsByTagName("SourceLocation")[0].getAttribute("DefaultValue")).toBe(`${origin}/addins/word/`);
    expect(doc.getElementsByTagName("SupportUrl")[0].getAttribute("DefaultValue")).toBe(`${origin}/addins/word/support/`);
    const urls = [...xml.matchAll(/https?:\/\/[^"<]+/g)].map((m) => m[0]).filter((u) => !u.includes("schemas.microsoft.com") && !u.includes("www.w3.org"));
    expect(urls.length).toBeGreaterThan(5);
    for (const u of urls) expect(u.startsWith(origin)).toBe(true);
  });

  it("keeps strings within Office's limits and every resource id defined once", () => {
    const doc = parse(wordManifest(PRODUCTION_ORIGIN, PRODUCTION_ADDIN_ID));
    const limits: Record<string, number> = { ShortStrings: 125, LongStrings: 250 };
    for (const [group, max] of Object.entries(limits)) {
      for (const s of doc.getElementsByTagName(`bt:${group}`)[0].getElementsByTagName("bt:String")) {
        expect(s.getAttribute("DefaultValue")!.length, s.getAttribute("id")!).toBeLessThanOrEqual(max);
      }
    }
    expect(doc.getElementsByTagName("Description")[0].getAttribute("DefaultValue")!.length).toBeLessThanOrEqual(250);
    const defined = [...doc.querySelectorAll("[id]")].filter((e) => e.tagName.startsWith("bt:")).map((e) => e.getAttribute("id"));
    expect(new Set(defined).size).toBe(defined.length);
    for (const ref of doc.querySelectorAll("[resid]")) expect(defined, ref.getAttribute("resid")!).toContain(ref.getAttribute("resid"));
  });

  it("gives an origin the same id every time, and another origin another id", async () => {
    const a = await addinIdFor("https://a.example");
    expect(a).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
    expect(await addinIdFor("https://a.example")).toBe(a);
    expect(await addinIdFor("https://b.example")).not.toBe(a);
  });

  it("pins the store add-in's id to the one production has always used", async () => {
    expect(await addinIdFor(LEGACY_PRODUCTION_ORIGIN)).toBe(PRODUCTION_ADDIN_ID);
  });

  it("keeps production's id on both production origins, and derives it elsewhere", async () => {
    expect(await manifestIdFor(PRODUCTION_ORIGIN)).toBe(PRODUCTION_ADDIN_ID);
    expect(await manifestIdFor(LEGACY_PRODUCTION_ORIGIN)).toBe(PRODUCTION_ADDIN_ID);
    expect(await manifestIdFor("https://papers.example.org")).toBe(await addinIdFor("https://papers.example.org"));
  });

  it("ships the production manifest as generated", async () => {
    await expect(wordManifest(PRODUCTION_ORIGIN, PRODUCTION_ADDIN_ID)).toMatchFileSnapshot(STATIC_MANIFEST);
  });
});
