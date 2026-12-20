// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from "vitest";
import type { Bibliography } from "../host";
import { BIB_TAG, CARET_SPACER, CITE_TAG, NOTES_REFUSED, NOTES_REFUSED_INSERT, bookmarkName, inlineEntryHtml, needsSpaceBefore, parseDialogMessage, resetBibliographyStyle, resetNotesRefused, wordHost } from "./word";

// A small stand-in for Word's object model: the body as a list of content
// controls and footnotes in reading order, a cursor, and the calls the host
// makes. Enough to check what the host asks Word to do, not how Word lays
// it out. Real Word still needs a manual pass.

type Node = Cc | Footnote;

/** A built-in style Word refuses, as Word on the web does "Bibliography";
 *  setting it fails the next sync, as a real batch would. */
let refusedStyle: string | null = null;
let pendingError: Error | null = null;
/** As Word on the web: "edge" refuses a footnote at a locked control's edge,
 *  "all" refuses every footnote. */
let footnoteRefusal: "none" | "edge" | "all" = "none";
const notAllowed = () => Object.assign(new Error("The action isn't supported by Word in a browser."), { code: "NotAllowed" });
/** Stands in for whatever Word returns from an operation it will refuse. */
const inert: unknown = new Proxy(() => inert, { get: (_t, k) => (k === "then" ? undefined : inert), apply: () => inert });

class Para {
  private style = "Normal";
  get styleBuiltIn() { return this.style; }
  set styleBuiltIn(v: string) {
    if (v === refusedStyle) pendingError = Object.assign(new Error("InvalidArgument"), { debugInfo: { errorLocation: "Paragraph.styleBuiltIn" } });
    else this.style = v;
  }
  leftIndent = 0;
  firstLineIndent = 0;
  spaceAfter = 0;
  text: string;
  bookmark: string | undefined;
  constructor(text: string) { this.text = text; }
  getRange() { return { insertBookmark: (name: string) => { this.bookmark = name; } }; }
}

class Cc {
  kind = "cc" as const;
  cannotEdit = false;
  cannotDelete = false;
  title = "";
  html: string | undefined;
  deleted: "kept" | "removed" | null = null;
  paras: Para[] = [];
  edits = 0;
  /** The link on the contents, "" for none; rewriting the contents drops it. */
  hyperlink = "";
  /** How the linked contents were made to look. */
  linkLook: { underline?: string; color?: string } = {};
  /** As in Word: HTML arrives in the HTML default font. */
  font: { name: string; size: number; color: string; load(): void } = { name: "Aptos", size: 11, color: "#1F1F1F", load() {} };
  doc: Doc;
  tag: string;
  text: string;
  constructor(doc: Doc, tag: string, text: string) {
    this.doc = doc;
    this.tag = tag;
    this.text = text;
  }
  get paragraphs() { return collection(this.paras); }
  assertEditable() { if (this.cannotEdit) throw new Error("AccessDenied: the control is locked"); }
  insertText(text: string) { this.assertEditable(); this.text = text; this.html = undefined; this.hyperlink = ""; this.edits++; }
  insertHtml(html: string) {
    this.assertEditable();
    this.html = html;
    this.hyperlink = "";
    this.font = { ...this.font, name: "Times New Roman", size: 12 };
    this.text = html.replace(/<[^>]+>/g, "");
    // As Word may: a numbered entry's "[1]" and its text in paragraphs of their own.
    this.paras = [...html.matchAll(/<p>(.*?)<\/p>/g)].flatMap((m) =>
      m[1].split("<br>").map((t) => new Para(t.replace(/<[^>]+>/g, ""))));
    this.edits++;
  }
  insertParagraph(text: string, where: string) {
    this.assertEditable();
    const p = new Para(text);
    if (where === "Start") { this.paras.unshift(p); this.text = text + this.text; }
    else { this.paras.push(p); this.text += text; }
    return p;
  }
  delete(keep: boolean) {
    // Word stops a batch at the operation it refused.
    if (pendingError) return;
    if (this.cannotDelete) throw new Error("AccessDenied");
    this.deleted = keep ? "kept" : "removed";
    this.doc.remove(this);
  }
  getRange(where = "Whole") {
    if (where === "Content") return this.contents();
    const r = new Range(this.doc, this.doc.pathOf(this), where === "After" ? 1 : 0, this);
    r.whole = where === "Whole";
    return r;
  }
  select() { this.doc.selected = this; }
  load() {}
  private contents() {
    // eslint-disable-next-line @typescript-eslint/no-this-alias
    const cc = this;
    return {
      load() {},
      get hyperlink() { return cc.hyperlink; },
      set hyperlink(v: string) { cc.assertEditable(); cc.hyperlink = v; },
      font: {
        set underline(v: string) { cc.linkLook.underline = v; },
        set color(v: string) { cc.linkLook.color = v; },
      },
    };
  }
}

class Footnote {
  kind = "footnote" as const;
  ccs: Cc[] = [];
  /** Words the writer typed in the footnote, besides its citations. */
  own = "";
  deleted = false;
  doc: Doc;
  constructor(doc: Doc) { this.doc = doc; }
  get body() {
    const ccs = this.ccs;
    const own = this.own;
    return {
      get text() { return ccs.map((c) => c.text).join("") + own; },
      load() {},
      contentControls: collection(this.ccs),
      paragraphs: { getFirst: () => ({ getRange: () => new Range(this.doc, { list: this.ccs, index: 0 }, 0) }) },
    };
  }
  get reference() {
    return {
      compareLocationWith: (r: Range) => ({ _: this.doc.comparisons++, value: this.doc.indexOf(this) < this.doc.indexOf(r.cc!) ? "Before" : "After" }),
      getRange: () => new Range(this.doc, this.doc.pathOf(this), 1),
    };
  }
  delete() { this.deleted = true; this.doc.remove(this); }
}

interface Path { list: Cc[] | Node[]; index: number }

class Range {
  doc: Doc;
  path: Path;
  offset: number;
  cc?: Cc;
  /** The whole of a control, as opposed to a point at or after it. */
  whole = false;
  constructor(doc: Doc, path: Path, offset: number, cc?: Cc) {
    this.doc = doc;
    this.path = path;
    this.offset = offset;
    this.cc = cc;
  }
  get at(): Path { return { list: this.path.list, index: this.path.index + this.offset }; }
  getRange(where: string) {
    return new Range(this.doc, this.path, where === "After" || where === "End" ? this.offset + (this.cc ? 1 : 0) : this.offset, this.cc);
  }
  insertText(text: string, where?: string) {
    if (text === " " && !this.whole && where === "After") {
      // A space in front of the citation to come.
      this.doc.spaceBefore = true;
      return this;
    }
    if (text === CARET_SPACER && !this.whole && where === "After") {
      // Plain text in front of the citation to come: what follows it is
      // inserted at the same point, and no control will hold it.
      this.doc.spacers.push(text);
      this.doc.leadSpacer = true;
      return { insertText: (t: string, w: string) => this.insertText(t, w) };
    }
    if (this.whole && where === "After") {
      // As in Word at the end of a paragraph: text inserted "after" a
      // control lands on its closing edge, inside it.
      this.doc.spacers.push(text);
      const cc = this.cc!;
      return { select: () => { this.doc.caretIn = cc; } };
    }
    const cc = new Cc(this.doc, "", text);
    // Once wrapped, this range is the control's contents: its end, and the
    // point "after" it, are still inside the control, as in Word.
    const inside = { select: () => { this.doc.caretIn = cc; } };
    let wrapped = false;
    return {
      cc,
      insertContentControl: () => { wrapped = true; this.at.list.splice(this.at.index, 0, cc as never); return cc; },
      getRange: () => (wrapped ? inside : new Range(this.doc, this.at, 1)),
      // Plain text after text no control holds yet: never wrapped later, so
      // a caret behind it is outside.
      insertText: (t: string, w: string) => {
        if (wrapped || w !== "After") throw new Error("unexpected insert");
        this.doc.spacers.push(t);
        const spacer = { select: () => { if (this.doc.spacerGone) throw new Error("ItemNotFound"); this.doc.caretIn = null; } };
        this.doc.spacer = spacer;
        return spacer;
      },
      select: inside.select,
    };
  }
  insertFootnote() {
    if (footnoteRefusal === "all" || (footnoteRefusal === "edge" && this.cc?.cannotEdit)) {
      pendingError = notAllowed();
      return inert as Footnote;
    }
    const fn = new Footnote(this.doc);
    (this.at.list as Node[]).splice(this.at.index, 0, fn);
    return fn;
  }
  get paragraphs() {
    const doc = this.doc;
    return {
      getFirst: () => ({ getRange: () => ({ expandTo: () => ({ text: doc.textBefore, load() {} }) }) }),
      getLast: () => ({ insertParagraph: () => ({ insertContentControl: () => {
      const cc = new Cc(this.doc, "", "");
      (this.at.list as Node[]).splice(this.at.index, 0, cc);
      return cc;
    } }) }) };
  }
  /** As in Word, the bare point after a control (nothing following it) is
   *  its closing edge, still inside; anywhere else, not in one. */
  select() { this.doc.caretIn = this.cc && this.offset === 1 ? this.cc : null; }
}

function collection<T>(items: T[]) {
  return { items, load() {} };
}

class Doc {
  nodes: Node[] = [];
  cursor = 0;
  /** The content control holding the cursor, if any. */
  cursorIn: Cc | null = null;
  /** The footnote holding the cursor, if any; the cursor is at its end. */
  cursorNote: Footnote | null = null;
  /** Reading-order comparisons asked of Word: the costly part of a scan. */
  comparisons = 0;
  selected: Cc | null = null;
  /** Where the add-in last put the caret: in a control, or not (null). */
  caretIn: Cc | null | undefined;
  /** Times the add-in handed the keyboard back to the document. */
  focused = 0;
  focusFails = false;
  /** Text the add-in put right after a control. */
  spacers: string[] = [];
  /** A spacer went in ahead of the last citation, so a caret just before
   *  it stands outside the control, not on its opening edge. */
  leadSpacer = false;
  spacer?: unknown;
  /** The writer undid the insert, taking the spacer with it. */
  spacerGone = false;
  /** The paragraph's text before the cursor. */
  textBefore = "";
  /** A space went in ahead of the last citation. */
  spaceBefore = false;
  /** Objects the add-in asked Word to keep track of across runs. */
  tracked = new Set<unknown>();
  allCcs(): Cc[] {
    return this.nodes.flatMap((n) => (n.kind === "cc" ? [n] : n.ccs));
  }
  indexOf(n: Node | Cc): number { return this.nodes.indexOf(n as Node); }
  pathOf(n: Node | Cc): Path {
    const top = this.nodes.indexOf(n as Node);
    if (top >= 0) return { list: this.nodes, index: top };
    const fn = this.nodes.find((x): x is Footnote => x.kind === "footnote" && x.ccs.includes(n as Cc))!;
    return { list: fn.ccs, index: fn.ccs.indexOf(n as Cc) };
  }
  remove(n: Node | Cc) {
    const p = this.pathOf(n);
    p.list.splice(p.index, 1);
  }
  context() {
    return makeContext(this);
  }
  cite(id: string, text: string, opts: { locked?: boolean } = {}): Cc {
    const cc = new Cc(this, CITE_TAG + id, text);
    cc.cannotEdit = opts.locked ?? true;
    return cc;
  }
}

function makeContext(doc: Doc) {
    const selection = () => {
      const holder = doc.caretIn === undefined ? doc.cursorIn : doc.caretIn;
      const parent = holder ?? { isNullObject: true, load() {} };
      const at = doc.cursorNote ? { list: doc.cursorNote.ccs, index: doc.cursorNote.ccs.length } : { list: doc.nodes, index: doc.cursor };
      return Object.assign(new Range(doc, at, 0), {
        parentContentControlOrNullObject: Object.assign(parent, { isNullObject: !holder }),
        parentBody: { type: doc.cursorNote ? "Footnote" : "MainDoc", load() {} },
      });
    };
    return {
      document: {
        body: {
          get contentControls() { return collection(doc.nodes.filter((n): n is Cc => n.kind === "cc")); },
          get footnotes() { return collection(doc.nodes.filter((n): n is Footnote => n.kind === "footnote")); },
        },
        contentControls: { getByTag: (tag: string) => collection(doc.allCcs().filter((c) => c.tag === tag)) },
        getSelection: selection,
        activeWindow: {
          setFocus: () => {
            if (doc.focusFails) throw new Error("GeneralException");
            doc.focused++;
          },
        },
      },
      sync: async () => {
        const e = pendingError;
        pendingError = null;
        if (e) throw e;
      },
      trackedObjects: { add: (o: unknown) => doc.tracked.add(o), remove: (o: unknown) => doc.tracked.delete(o) },
    };
}

let doc: Doc;
let notes = true;
let desktop = false;
let links = true;
let settings: Map<string, unknown>;

beforeEach(() => {
  doc = new Doc();
  notes = true;
  desktop = false;
  links = true;
  refusedStyle = null;
  pendingError = null;
  footnoteRefusal = "none";
  resetBibliographyStyle();
  resetNotesRefused();
  settings = new Map();
  localStorage.clear();
  const g = globalThis as Record<string, unknown>;
  g.Word = {
    run: (a: unknown, b?: (ctx: unknown) => unknown) => (b ?? (a as (ctx: unknown) => unknown))(doc.context()),
    InsertLocation: { replace: "Replace", end: "End", start: "Start", after: "After", before: "Before" },
    RangeLocation: { whole: "Whole", start: "Start", end: "End", before: "Before", after: "After", content: "Content" },
    UnderlineType: { none: "None" },
    SelectionMode: { select: "Select", end: "End" },
  };
  g.Office = {
    AsyncResultStatus: { Succeeded: "succeeded" },
    context: {
      partitionKey: "",
      requirements: { isSetSupported: (name: string, v: string) =>
        (name === "WordApi" && (v === "1.5" ? notes : v === "1.4" ? links : true)) || (name === "WordApiDesktop" && desktop) },
      document: {
        settings: {
          get: (k: string) => settings.get(k) ?? null,
          set: (k: string, v: unknown) => settings.set(k, v),
          saveAsync: (cb: (r: unknown) => void) => cb({ status: "succeeded" }),
          refreshAsync: (cb: (r: unknown) => void) => cb({ status: "succeeded" }),
        },
      },
    },
  };
});

const bib: Bibliography = { html: ["<i>Alpha</i>. 2001.", "Beta. 2002."], text: ["Alpha. 2001.", "Beta. 2002."], hangingIndent: true, ids: ["a", "b"] };

describe("wordHost.listCitations", () => {
  it("lists body citations and footnote citations in reading order", async () => {
    const fn1 = new Footnote(doc);
    fn1.ccs.push(doc.cite("n1", "Ant, Alpha."));
    const fn2 = new Footnote(doc);
    fn2.ccs.push(doc.cite("n2", "Bee, Beta."));
    doc.nodes.push(doc.cite("a", "(Ant)"), fn1, new Cc(doc, "someone-else's control", "x"), doc.cite("b", "(Bee)"), fn2, doc.cite("c", "(Cat)"));
    expect(await wordHost.listCitations()).toEqual([
      { id: "a" },
      { id: "n1", note: 1 },
      { id: "b" },
      { id: "n2", note: 2 },
      { id: "c" },
    ]);
  });

  it("does not look for footnotes where Word has none", async () => {
    notes = false;
    doc.nodes.push(doc.cite("a", "(Ant)"));
    expect(await wordHost.listCitations()).toEqual([{ id: "a" }]);
    expect(wordHost.supportsNotes).toBe(false);
  });
});

describe("wordHost.insertCitation", () => {
  it("inserts a locked citation at the cursor", async () => {
    doc.nodes.push(doc.cite("a", "[1]"));
    doc.cursor = 0;
    await wordHost.insertCitation("new", { text: "[1]" });
    expect(doc.nodes.map((n) => (n as Cc).tag)).toEqual([CITE_TAG + "new", CITE_TAG + "a"]);
    expect((doc.nodes[0] as Cc).cannotEdit).toBe(true);
  });

  it("puts a space between a word and the citation, and none after a space or before a superscript", async () => {
    doc.textBefore = "We will install";
    await wordHost.insertCitation("new", { text: "[1]" });
    expect(doc.spaceBefore).toBe(true);
    expect(doc.spacers).toEqual([CARET_SPACER, CARET_SPACER]);

    doc = new Doc();
    doc.textBefore = "We will install ";
    await wordHost.insertCitation("new", { text: "[1]" });
    expect(doc.spaceBefore).toBe(false);

    doc = new Doc();
    doc.textBefore = "as shown";
    await wordHost.insertCitation("new", { text: "1", html: "<sup>1</sup>" });
    expect(doc.spaceBefore).toBe(false);
  });

  it("says plainly when Word refuses a footnote for a new citation, and stops offering footnote styles", async () => {
    footnoteRefusal = "all";
    await expect(wordHost.insertCitation("new", { text: "Ant." }, { note: true })).rejects.toThrow(NOTES_REFUSED_INSERT);
    expect(wordHost.supportsNotes).toBe(false);
  });

  it("leaves the caret after the citation, outside the locked control, so typing goes on", async () => {
    await wordHost.insertCitation("new", { text: "[1]" });
    expect(doc.caretIn).toBeNull();
    // Invisible: the citation reads the same.
    expect(doc.spacers).toEqual([CARET_SPACER, CARET_SPACER]);
  });

  it("puts a spacer in front too, so a caret moved to the citation's start is not trapped in it", async () => {
    await wordHost.insertCitation("new", { text: "[1]" });
    expect(doc.leadSpacer).toBe(true);
    expect((doc.nodes[0] as Cc).text).toBe("[1]");
  });

  it("puts the caret back behind the spacer after the renumbering moved it, and says it is outside", async () => {
    await wordHost.insertCitation("new", { text: "[1]" });
    const cc = doc.nodes[0] as Cc;
    expect(doc.tracked.has(doc.spacer)).toBe(true);
    doc.caretIn = cc; // a rewrite of the citation took the caret inside
    expect(await wordHost.restoreCaret!()).toBe(true);
    expect(doc.caretIn).toBeNull();
    expect(doc.tracked.size).toBe(0);
  });

  it("says so when the caret cannot be put back outside the citation", async () => {
    await wordHost.insertCitation("new", { text: "[1]" });
    doc.caretIn = doc.nodes[0] as Cc;
    doc.spacerGone = true;
    expect(await wordHost.restoreCaret!()).toBe(false);
  });

  it("hands the keyboard back to the document where Word can, so typing needs no click", async () => {
    desktop = true;
    await wordHost.insertCitation("new", { text: "[1]" });
    await wordHost.restoreCaret!();
    expect(doc.focused).toBe(1);
    expect(wordHost.returnsFocus).toBe(true);
  });

  it("leaves the keyboard alone where Word cannot hand it back", async () => {
    await wordHost.insertCitation("new", { text: "[1]" });
    await wordHost.restoreCaret!();
    expect(doc.focused).toBe(0);
    expect(wordHost.returnsFocus).toBe(false);
  });

  it("still counts the citation as inserted when focusing the document fails", async () => {
    desktop = true;
    doc.focusFails = true;
    await wordHost.insertCitation("new", { text: "[1]" });
    await wordHost.restoreCaret!();
    expect(doc.nodes.map((n) => (n as Cc).tag)).toEqual([CITE_TAG + "new"]);
  });

  it("moves out of a citation the cursor is inside rather than writing into it", async () => {
    const a = doc.cite("a", "[1]");
    doc.nodes.push(a, doc.cite("b", "[2]"));
    doc.cursorIn = a;
    await wordHost.insertCitation("new", { text: "[2]" });
    expect(doc.nodes.map((n) => (n as Cc).tag.slice(CITE_TAG.length))).toEqual(["a", "new", "b"]);
    expect(a.text).toBe("[1]");
  });

  it("refuses to insert inside the bibliography", async () => {
    const b = new Cc(doc, BIB_TAG, "Alpha.");
    doc.nodes.push(b);
    doc.cursorIn = b;
    await expect(wordHost.insertCitation("new", { text: "[1]" })).rejects.toThrow(/in the bibliography/);
    expect(doc.nodes).toHaveLength(1);
  });

  it("writes a note-style citation into the footnote holding the cursor, not a new one", async () => {
    const fn = new Footnote(doc);
    fn.own = "See";
    doc.nodes.push(fn);
    doc.cursorNote = fn;
    await wordHost.insertCitation("n", { text: "Ant, Alpha." }, { note: true });
    expect(doc.nodes).toEqual([fn]);
    expect(fn.ccs.map((c) => c.tag)).toEqual([CITE_TAG + "n"]);
    expect(doc.caretIn).toBeNull();
  });

  it("keeps a citation's italics in the text, in the surrounding font", async () => {
    await wordHost.insertCitation("i", { text: "Ant, Alpha (2001)", html: "Ant, <i>Alpha</i> (2001)" });
    const cc = doc.nodes[0] as Cc;
    expect(cc.html).toBe("Ant, <i>Alpha</i> (2001)");
    expect(cc.font).toMatchObject({ name: "Aptos", size: 11 });
    expect(cc.cannotEdit).toBe(true);
  });

  it("writes plain text when the HTML has no formatting", async () => {
    await wordHost.insertCitation("p", { text: "(Ant, 2001)", html: "(Ant, 2001)" });
    expect((doc.nodes[0] as Cc).html).toBeUndefined();
  });

  it("puts a note-style citation in a new footnote", async () => {
    await wordHost.insertCitation("n", { text: "Ant, Alpha.", html: "Ant, <i>Alpha</i>." }, { note: true });
    const fn = doc.nodes[0] as Footnote;
    expect(fn.kind).toBe("footnote");
    expect(fn.ccs[0].tag).toBe(CITE_TAG + "n");
    expect(fn.ccs[0].html).toBe("Ant, <i>Alpha</i>.");
    expect(fn.ccs[0].cannotEdit).toBe(true);
  });
});

describe("wordHost.setCitationTexts", () => {
  it("rewrites changed citations, leaves the rest untouched, and relocks them", async () => {
    const a = doc.cite("a", "[1]");
    const b = doc.cite("b", "[2]");
    doc.nodes.push(a, b);
    await wordHost.setCitationTexts({ a: { text: "[2]" }, b: { text: "[2]" } });
    expect(a.text).toBe("[2]");
    expect(a.cannotEdit).toBe(true);
    expect(b.edits).toBe(0);
  });

  it("links a citation to its paper's bibliography entry, keeping the text's look", async () => {
    const a = doc.cite("a", "[1]");
    doc.nodes.push(a);
    await wordHost.setCitationTexts({ a: { text: "[1]", link: "doc-1" } });
    expect(a.hyperlink).toBe(`#${bookmarkName("doc-1")}`);
    expect(a.linkLook).toEqual({ underline: "None", color: "#1F1F1F" });
    expect(a.cannotEdit).toBe(true);

    // Already linked there: left alone.
    const edits = a.edits;
    await wordHost.setCitationTexts({ a: { text: "[1]", link: "doc-1" } });
    expect(a.edits).toBe(edits);

    // Links turned off: the link goes, the text stays.
    await wordHost.setCitationTexts({ a: { text: "[1]" } });
    expect(a.hyperlink).toBe("");
    expect(a.text).toBe("[1]");
  });

  it("neither links nor reads links where Word has no bookmarks", async () => {
    links = false;
    const a = doc.cite("a", "[1]");
    doc.nodes.push(a);
    await wordHost.setCitationTexts({ a: { text: "[1]" } });
    expect(a.edits).toBe(0);
    expect(wordHost.supportsLinks).toBe(false);
  });

  it("does not work out reading order, which it does not need", async () => {
    const fn = new Footnote(doc);
    fn.ccs.push(doc.cite("n", "Ant."));
    doc.nodes.push(doc.cite("a", "[1]"), fn);
    await wordHost.setCitationTexts({ a: { text: "[2]" }, n: { text: "Bee." } });
    expect(doc.comparisons).toBe(0);
    await wordHost.listCitations();
    expect(doc.comparisons).toBeGreaterThan(0);
  });
});

describe("wordHost.writeBibliography", () => {
  it("creates it after the cursor's paragraph, in Word's Bibliography style, with a heading", async () => {
    await wordHost.writeBibliography(bib, true, { heading: "References" });
    const cc = doc.nodes[0] as Cc;
    expect(cc.tag).toBe(BIB_TAG);
    expect(cc.paras.map((p) => [p.text, p.styleBuiltIn])).toEqual([
      ["References", "Heading1"],
      ["Alpha. 2001.", "Bibliography"],
      ["Beta. 2002.", "Bibliography"],
    ]);
    expect(cc.paras[1]).toMatchObject({ leftIndent: 36, firstLineIndent: -36 });
    expect(cc.cannotEdit).toBe(true);

    // Rewriting unlocks it first.
    await wordHost.writeBibliography({ ...bib, html: ["Beta. 2002."] }, false);
    expect(cc.paras.map((p) => p.text)).toEqual(["Beta. 2002."]);
  });

  it("still formats, bookmarks and locks it where Word refuses the Bibliography style (Word on the web)", async () => {
    refusedStyle = "Bibliography";
    expect(await wordHost.writeBibliography(bib, true, { heading: "References", links: true })).toBe(true);
    const cc = doc.nodes[0] as Cc;
    expect(cc.paras.map((p) => [p.text, p.styleBuiltIn])).toEqual([
      ["References", "Heading1"],
      ["Alpha. 2001.", "Normal"],
      ["Beta. 2002.", "Normal"],
    ]);
    expect(cc.paras[1]).toMatchObject({ leftIndent: 36, firstLineIndent: -36, spaceAfter: 6, bookmark: bookmarkName("a") });
    expect(cc.cannotEdit).toBe(true);

    // Not asked again on the next rewrite.
    await wordHost.writeBibliography({ ...bib, html: ["Beta. 2002."] }, false, { force: true });
    expect(pendingError).toBeNull();
    expect(cc.cannotEdit).toBe(true);
  });

  it("leaves a bibliography whose text has not changed alone", async () => {
    await wordHost.writeBibliography(bib, true, { heading: "References" });
    const cc = doc.nodes[0] as Cc;
    const edits = cc.edits;
    await wordHost.writeBibliography(bib, false, { heading: "References" });
    expect(cc.edits).toBe(edits);
    await wordHost.writeBibliography(bib, false);
    expect(cc.edits).toBe(edits + 1);
  });

  it("rewrites an unchanged bibliography when the style changed", async () => {
    await wordHost.writeBibliography(bib, true);
    const cc = doc.nodes[0] as Cc;
    const edits = cc.edits;
    await wordHost.writeBibliography(bib, false, { force: true });
    expect(cc.edits).toBe(edits + 1);
  });

  it("does nothing when there is none and none was asked for", async () => {
    expect(await wordHost.writeBibliography(bib, false)).toBe(false);
    expect(doc.nodes).toHaveLength(0);
  });

  it("says whether the document has a bibliography afterwards", async () => {
    expect(await wordHost.writeBibliography(bib, true)).toBe(true);
    expect(await wordHost.writeBibliography(bib, false)).toBe(true);
  });

  it("bookmarks each entry for citations to link to, past the heading", async () => {
    await wordHost.writeBibliography(bib, true, { heading: "References", links: true });
    const cc = doc.nodes[0] as Cc;
    expect(cc.paras.map((p) => p.bookmark)).toEqual([undefined, bookmarkName("a"), bookmarkName("b")]);
  });

  it("finds entries Word split into paragraphs by their text", async () => {
    const numbered: Bibliography = {
      html: ["[1]<br>Alpha. 2001.", "[2]<br>Beta. 2002."],
      text: ["[1] Alpha. 2001.", "[2] Beta. 2002."],
      hangingIndent: false,
      ids: ["a", "b"],
    };
    await wordHost.writeBibliography(numbered, true, { links: true });
    const cc = doc.nodes[0] as Cc;
    expect(cc.paras.map((p) => [p.text, p.bookmark])).toEqual([
      ["[1]", bookmarkName("a")],
      ["Alpha. 2001.", undefined],
      ["[2]", bookmarkName("b")],
      ["Beta. 2002.", undefined],
    ]);
  });

  it("adds no bookmarks unless asked", async () => {
    await wordHost.writeBibliography(bib, true);
    expect((doc.nodes[0] as Cc).paras.every((p) => p.bookmark === undefined)).toBe(true);
  });

  it("sends citeproc's entries as one paragraph each, with no div inside a paragraph", async () => {
    const fromCiteproc: Bibliography = {
      ...bib,
      html: ['<div class="csl-entry">Ant, A. (2001). <i>Alpha</i>.</div>', '<div class="csl-entry">Bee, B. (2002). Beta.</div>'],
      text: ["Ant, A. (2001). Alpha.", "Bee, B. (2002). Beta."],
    };
    await wordHost.writeBibliography(fromCiteproc, true);
    const cc = doc.nodes[0] as Cc;
    expect(cc.html).not.toContain("<div");
    expect(new DOMParser().parseFromString(cc.html!, "text/html").body.children).toHaveLength(2);
    expect(cc.paras.map((p) => p.text)).toEqual(fromCiteproc.text);
    for (const p of cc.paras) expect(p).toMatchObject({ leftIndent: 36, firstLineIndent: -36, spaceAfter: 6 });
  });

  it("rewrites a bibliography whose text is unchanged but whose indents are missing", async () => {
    await wordHost.writeBibliography(bib, true, { heading: "References" });
    const cc = doc.nodes[0] as Cc;
    cc.paras[2].leftIndent = 0;
    cc.paras[2].firstLineIndent = 0;
    const edits = cc.edits;
    await wordHost.writeBibliography(bib, false, { heading: "References" });
    expect(cc.edits).toBe(edits + 1);
    expect(cc.paras[2]).toMatchObject({ leftIndent: 36, firstLineIndent: -36 });
  });
});

describe("needsSpaceBefore", () => {
  it("wants a space after a word, a number or closing punctuation only", () => {
    for (const prev of ["l", "2", ")", "]", ".", ",", "é", "”"]) expect(needsSpaceBefore(prev), prev).toBe(true);
    for (const prev of ["", " ", "\u00a0", "(", "[", "—"]) expect(needsSpaceBefore(prev), JSON.stringify(prev)).toBe(false);
    expect(needsSpaceBefore("l", "<sup>1</sup>")).toBe(false);
  });
});

describe("inlineEntryHtml", () => {
  it("turns citeproc's divs into spans, a space between a numbered entry's label and text", () => {
    expect(inlineEntryHtml('<div class="csl-entry">Ant. <i>Alpha</i>.</div>')).toBe('<span>Ant. <i>Alpha</i>.</span>');
    expect(inlineEntryHtml('<div class="csl-entry"><div class="csl-left-margin">[1]</div><div class="csl-right-inline">Ant. Alpha.</div></div>'))
      .toBe("<span><span>[1] </span><span>Ant. Alpha.</span></span>");
    expect(inlineEntryHtml("Beta. 2002.")).toBe("Beta. 2002.");
  });
});

describe("wordHost editing helpers", () => {
  it("renames citations by reading-order position", async () => {
    doc.nodes.push(doc.cite("a", "[1]"), doc.cite("a", "[1]"));
    await wordHost.renameCitations!([{ index: 1, id: "copy" }]);
    expect(await wordHost.listCitations()).toEqual([{ id: "a" }, { id: "copy" }]);
  });

  it("reports the citation holding the cursor", async () => {
    const a = doc.cite("a", "[1]");
    doc.nodes.push(a);
    expect(await wordHost.citationAtCursor!()).toBeNull();
    doc.cursorIn = a;
    expect(await wordHost.citationAtCursor!()).toBe("a");
  });

  it("moves citations into footnotes and back", async () => {
    doc.nodes.push(doc.cite("a", "(Ant)"), doc.cite("b", "(Bee)"));
    await wordHost.convertCitations!(true);
    expect(await wordHost.listCitations()).toEqual([{ id: "a", note: 1 }, { id: "b", note: 2 }]);

    await wordHost.convertCitations!(false);
    expect(await wordHost.listCitations()).toEqual([{ id: "a" }, { id: "b" }]);
  });

  it("unlocks a citation before putting a footnote at it, as Word on the web needs", async () => {
    footnoteRefusal = "edge";
    doc.nodes.push(doc.cite("a", "(Ant)"), doc.cite("b", "(Bee)"));
    await wordHost.convertCitations!(true);
    expect(await wordHost.listCitations()).toEqual([{ id: "a", note: 1 }, { id: "b", note: 2 }]);
  });

  it("leaves the document as it was, and stops offering footnotes, where Word refuses them", async () => {
    footnoteRefusal = "all";
    const a = doc.cite("a", "(Ant)");
    doc.nodes.push(a, doc.cite("b", "(Bee)"));
    expect(wordHost.supportsNotes).toBe(true);
    await expect(wordHost.convertCitations!(true)).rejects.toThrow(NOTES_REFUSED);
    expect(await wordHost.listCitations()).toEqual([{ id: "a" }, { id: "b" }]);
    expect(a.cannotEdit).toBe(true);
    expect(wordHost.supportsNotes).toBe(false);
    expect(wordHost.notesHint).toContain("Windows or Mac");
  });

  it("keeps a footnote's own words when its citations move back into the text", async () => {
    const fn = new Footnote(doc);
    fn.ccs.push(doc.cite("a", "Ant, Alpha."));
    fn.own = " On this point see also the appendix.";
    doc.nodes.push(fn);
    await wordHost.convertCitations!(false);
    expect(fn.deleted).toBe(false);
    expect(fn.ccs).toHaveLength(0);
    expect(await wordHost.listCitations()).toEqual([{ id: "a" }]);
  });

  it("puts every citation of one footnote back in the text, none inside another", async () => {
    const fn = new Footnote(doc);
    fn.ccs.push(doc.cite("a", "Ant."), doc.cite("b", "Bee."));
    doc.nodes.push(fn);
    await wordHost.convertCitations!(false);
    expect(fn.deleted).toBe(true);
    expect(await wordHost.listCitations()).toEqual([{ id: "a" }, { id: "b" }]);
  });

  it("unlinks every citation and the bibliography, keeping their text", async () => {
    const a = doc.cite("a", "[1]");
    const b = new Cc(doc, BIB_TAG, "Alpha.");
    b.cannotEdit = true;
    doc.nodes.push(a, b);
    await wordHost.unlinkCitations!();
    expect([a.deleted, b.deleted]).toEqual(["kept", "kept"]);
  });

  it("selects a citation, and says so when it is gone", async () => {
    const a = doc.cite("a", "[1]");
    doc.nodes.push(a);
    await wordHost.selectCitation!("a");
    expect(doc.selected).toBe(a);
    await expect(wordHost.selectCitation!("gone")).rejects.toThrow(/no longer/);
  });
});

describe("wordHost storage", () => {
  it("keeps the key out of the document and per storage partition", async () => {
    (globalThis as { Office: { context: { partitionKey: string } } }).Office.context.partitionKey = "p1";
    await wordHost.setToken("ext_abc");
    expect(localStorage.getItem("p1technorag.addinKey")).toBe("ext_abc");
    expect(await wordHost.getToken()).toBe("ext_abc");
    expect([...settings.keys()]).toEqual([]);
    await wordHost.setToken(null);
    expect(await wordHost.getToken()).toBeNull();
  });

  it("round-trips the document's data", async () => {
    await wordHost.saveData({ version: 1, style: "ieee", clusters: { c: ["a"] }, items: {} });
    expect(await wordHost.loadData({ fresh: true })).toMatchObject({ style: "ieee", clusters: { c: ["a"] } });
  });
});

describe("bookmarkName", () => {
  it("is a hidden, valid Word bookmark name, stable per paper", () => {
    for (const id of ["a", "0f8e2c1a-1b2c-4d5e-8f90-123456789abc", "x".repeat(200), "ünï côdé/id"]) {
      expect(bookmarkName(id)).toMatch(/^_[A-Za-z0-9_]{1,39}$/);
      expect(bookmarkName(id)).toBe(bookmarkName(id));
    }
    expect(bookmarkName("a")).not.toBe(bookmarkName("b"));
  });
});

describe("parseDialogMessage", () => {
  const self = "https://amberglow.app";
  it("accepts a key from our own origin only", () => {
    expect(parseDialogMessage(JSON.stringify({ type: "key", token: "ext_1" }), self, self)).toEqual({ type: "key", token: "ext_1" });
    expect(parseDialogMessage(JSON.stringify({ type: "key", token: "ext_1" }), "https://evil.example", self)).toBeNull();
    expect(parseDialogMessage(JSON.stringify({ type: "key", token: "eyJhbGciOi" }), self, self)).toBeNull();
    expect(parseDialogMessage("not json", self, self)).toBeNull();
    expect(parseDialogMessage(JSON.stringify({ type: "error", text: "no" }), undefined, self)).toEqual({ type: "error", text: "no" });
  });

  it("accepts a confirmation from our own origin only", () => {
    expect(parseDialogMessage(JSON.stringify({ type: "confirm" }), self, self)).toEqual({ type: "confirm" });
    expect(parseDialogMessage(JSON.stringify({ type: "confirm" }), "https://evil.example", self)).toBeNull();
  });
});
