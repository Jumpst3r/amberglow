/// <reference types="office-js" />
import type { Bibliography, BibliographyOptions, CitationMark, CitationText, DocHost, StoredData } from "../host";

// Citations and the bibliography are content controls, found again by tag.
// The tag carries only the cluster id; which papers a cluster cites lives in
// the document's add-in settings with their CSL, so it survives copy-paste
// within the document and travels with the .docx.
export const CITE_TAG = "technorag:cite:";
export const BIB_TAG = "technorag:bib";
const SETTINGS_KEY = "technorag";
const TOKEN_KEY = "technorag.addinKey";

/** The page Office opens in a dialog to sign in and mint a key. */
export const CONNECT_PATH = "/addins/word/connect/";

/** Above this many body citations × footnotes, reading order is not worked
 *  out across the two (every pair costs a comparison). */
const MAX_ORDER_COMPARISONS = 20_000;

function settingsCall(fn: (cb: (r: Office.AsyncResult<unknown>) => void) => void): Promise<void> {
  return new Promise((resolve, reject) => {
    fn((r) => (r.status === Office.AsyncResultStatus.Succeeded ? resolve() : reject(new Error(r.error.message))));
  });
}

/** Footnotes arrived in WordApi 1.5: Word 2021+, Microsoft 365, the web. */
/** Bookmarks (WordApi 1.4) for citations to link to; hyperlinks are 1.3. */
function linksSupported(): boolean {
  try {
    return Office.context.requirements.isSetSupported("WordApi", "1.4");
  } catch {
    return false;
  }
}

/**
 * The bookmark on a paper's bibliography entry. Word allows letters, digits
 * and underscores, at most 40 characters; a leading underscore hides it from
 * the Bookmarks dialog. Document ids can be longer or carry other
 * characters, so they are hashed (64-bit FNV-1a): stable across rewrites,
 * so a citation's link survives the bibliography being rewritten.
 */
export function bookmarkName(docId: string): string {
  let h = 0xcbf29ce484222325n;
  for (const ch of new TextEncoder().encode(docId)) {
    h ^= BigInt(ch);
    h = (h * 0x100000001b3n) & 0xffffffffffffffffn;
  }
  return `_AgRef_${h.toString(36)}`;
}

/** Word desktop builds that can hand the keyboard back to the document. */
function focusSupported(): boolean {
  try {
    return Office.context.requirements.isSetSupported("WordApiDesktop", "1.4");
  } catch {
    return false;
  }
}

/**
 * Gives the keyboard back to the document so the writer can keep typing
 * after the caret without clicking. Best effort: a failure here must not
 * turn a citation that went in into an error.
 */
async function focusDocument(ctx: Word.RequestContext) {
  if (!focusSupported()) return;
  try {
    ctx.document.activeWindow.setFocus();
    await ctx.sync();
  } catch {
    // The writer clicks in the document instead.
  }
}

function notesSupported(): boolean {
  try {
    return Office.context.requirements.isSetSupported("WordApi", "1.5");
  } catch {
    return false;
  }
}

/** Set once this Word refused to put a citation in a footnote: footnote
 *  styles are then hidden, as where the API is missing. */
let notesRefused = false;

/** For tests: forget that Word refused footnotes. */
export function resetNotesRefused() {
  notesRefused = false;
}

export const NOTES_REFUSED =
  "This version of Word can't put citations in footnotes, so the style was not changed. Choose another style, or open the document in the Word app for Windows or Mac to use a footnote style.";

export const NOTES_REFUSED_INSERT =
  "This version of Word can't put citations in footnotes, so nothing was inserted. Choose another style in Preferences, or open the document in the Word app for Windows or Mac.";

/** Whether Word refused an operation as unavailable here, rather than failing it. */
function isRefusal(err: unknown): boolean {
  const code = (err as { code?: string } | null)?.code;
  return code === "NotAllowed" || code === "ApiNotFound" || code === "NotImplemented" || code === "AccessDenied";
}

function clusterOf(cc: Word.ContentControl): string | null {
  return cc.tag?.startsWith(CITE_TAG) ? cc.tag.slice(CITE_TAG.length) : null;
}

interface FoundCitation {
  cc: Word.ContentControl;
  id: string;
  /** The footnote holding it, 1-based. */
  note?: number;
  footnote?: Word.NoteItem;
}

/**
 * Every citation in reading order: those in the body and those in
 * footnotes, each footnote's citations placed where its reference mark is.
 * Callers that do not need the order pass `ordered: false` and skip working
 * it out, which costs a comparison per body citation and footnote.
 */
async function findCitations(ctx: Word.RequestContext, props = "items/tag", ordered = true): Promise<FoundCitation[]> {
  const body = ctx.document.body.contentControls;
  body.load(props);
  const notes = notesSupported() ? ctx.document.body.footnotes : null;
  notes?.load("items");
  await ctx.sync();

  const inBody: FoundCitation[] = [];
  for (const cc of body.items) {
    const id = clusterOf(cc);
    if (id) inBody.push({ cc, id });
  }
  if (!notes || notes.items.length === 0) return inBody;

  const perNote = notes.items.map((n) => {
    const ccs = n.body.contentControls;
    ccs.load(props);
    return ccs;
  });
  await ctx.sync();
  const inNotes: FoundCitation[][] = perNote.map((ccs, i) =>
    ccs.items.flatMap((cc) => {
      const id = clusterOf(cc);
      return id ? [{ cc, id, note: i + 1, footnote: notes.items[i] }] : [];
    }),
  );
  if (inBody.length === 0) return inNotes.flat();
  if (!ordered) return [...inBody, ...inNotes.flat()];

  // Where each body citation falls among the footnote marks.
  let before: number[];
  if (inBody.length * notes.items.length > MAX_ORDER_COMPARISONS) {
    before = inBody.map(() => 0);
  } else {
    const relations = inBody.map((c) => notes.items.map((n) => n.reference.compareLocationWith(c.cc.getRange())));
    await ctx.sync();
    before = relations.map((rs) => rs.filter((r) => r.value === "Before" || r.value === "AdjacentBefore").length);
  }
  const out: FoundCitation[] = [];
  let b = 0;
  for (let k = 0; k <= notes.items.length; k++) {
    while (b < inBody.length && before[b] <= k) out.push(inBody[b++]);
    if (k < notes.items.length) out.push(...inNotes[k]);
  }
  return out;
}

/** Whether citeproc's HTML carries formatting plain text would lose. */
function hasMarkup(html: string | undefined): html is string {
  return Boolean(html && /<(i|b|em|strong|sup|sub|span)\b/i.test(html));
}

interface FontLook { name?: string | null; size?: number | null; color?: string | null }

/**
 * Writes inside a locked citation, then locks it again. Formatting (an
 * italic title) goes in as HTML; Word then sets the HTML default font, so
 * the font the citation had, the surrounding text's, is put back.
 *
 * Replacing the contents also drops a link the citation had; with
 * `text.link` a new one goes on, to that paper's bibliography entry. Word
 * shows links blue and underlined, which a citation should not be, so the
 * surrounding text's look is put back.
 */
function rewrite(cc: Word.ContentControl, text: CitationText, font?: FontLook) {
  cc.cannotEdit = false;
  if (hasMarkup(text.html)) {
    cc.insertHtml(text.html, Word.InsertLocation.replace);
    if (font?.name) cc.font.name = font.name;
    if (font?.size) cc.font.size = font.size;
  } else {
    cc.insertText(text.text, Word.InsertLocation.replace);
  }
  if (text.link) {
    const range = cc.getRange(Word.RangeLocation.content);
    range.hyperlink = `#${bookmarkName(text.link)}`;
    range.font.underline = Word.UnderlineType.none;
    if (font?.color) range.font.color = font.color;
  }
  // Edits would be overwritten by the next refresh; say so by refusing them.
  cc.cannotEdit = true;
}

/** Rewrites a citation just inserted as plain text with its formatting,
 *  in the font the plain text took from its surroundings. */
async function keepFormatting(ctx: Word.RequestContext, cc: Word.ContentControl, text: CitationText) {
  if (!hasMarkup(text.html)) return;
  cc.font.load("name,size");
  await ctx.sync();
  rewrite(cc, text, { name: cc.font.name, size: cc.font.size });
}

function makeCitation(range: Word.Range, clusterId: string): Word.ContentControl {
  const cc = range.insertContentControl();
  cc.tag = CITE_TAG + clusterId;
  cc.title = "Citation";
  cc.cannotEdit = true;
  return cc;
}

/**
 * Whether a citation needs a space in front: it follows a word, a number or
 * closing punctuation ("install(Doe, 2020)" reads as a typo). A superscript
 * citation sits against the word, as its styles want.
 */
export function needsSpaceBefore(prev: string, html?: string): boolean {
  if (html && /^\s*<sup\b/i.test(html)) return false;
  return /[\p{L}\p{N})\].,;:!?'"’”]/u.test(prev);
}

/** The character before a point in the text, "" at a paragraph's start or
 *  where Word cannot say. Caret spacers do not count. */
async function charBefore(ctx: Word.RequestContext, at: Word.Range): Promise<string> {
  try {
    const before = at.paragraphs.getFirst().getRange(Word.RangeLocation.start).expandTo(at);
    before.load("text");
    await ctx.sync();
    return (before.text ?? "").split(CARET_SPACER).join("").slice(-1);
  } catch {
    return "";
  }
}

/** Zero-width space: invisible text on either side of a new citation, for
 *  the caret to stand on without being inside the locked control. */
export const CARET_SPACER = "​";

/** The spacer behind the citation just inserted, held until restoreCaret. */
let caretSpacer: Word.Range | null = null;

const CURSOR_IN_BIBLIOGRAPHY = "The cursor is in the bibliography. Click in the text where the citation should go, then try again.";

/**
 * Where a new citation goes: the end of the selection, moved out of a
 * citation it falls inside (which is locked). Inside the bibliography it
 * would be erased by the next rewrite, so that is refused. `inNote` when the
 * cursor is in a footnote or endnote, where Word cannot add another.
 */
async function insertionPoint(ctx: Word.RequestContext): Promise<{ at: Word.Range; inNote: boolean; inText?: boolean }> {
  const selection = ctx.document.getSelection();
  const parent = selection.parentContentControlOrNullObject;
  parent.load("tag");
  const body = notesSupported() ? selection.parentBody : null;
  body?.load("type");
  await ctx.sync();
  const inNote = body?.type === "Footnote" || body?.type === "Endnote";
  if (parent.isNullObject) return { at: selection.getRange(Word.RangeLocation.end), inNote, inText: true };
  if (parent.tag === BIB_TAG) throw new Error(CURSOR_IN_BIBLIOGRAPHY);
  if (clusterOf(parent)) return { at: parent.getRange(Word.RangeLocation.after), inNote };
  return { at: selection.getRange(Word.RangeLocation.end), inNote };
}

/**
 * Puts a bookmark on each entry's first paragraph, for citations to link to.
 * Rewriting the bibliography dropped the old ones; the names are stable.
 * Entries are found by their text, not their position: Word may break one
 * entry into several paragraphs (a numbered style's "[1]" and its text).
 */
function bookmarkEntries(paragraphs: Word.Paragraph[], b: Bibliography) {
  const squash = (t: string) => t.replace(/\s+/g, "");
  let at = 0;
  b.ids.forEach((id, i) => {
    const want = squash(b.text[i] ?? "");
    if (!id || !want) return;
    for (; at < paragraphs.length; at++) {
      const have = squash(paragraphs[at].text ?? "");
      if (have && want.startsWith(have)) {
        paragraphs[at].getRange(Word.RangeLocation.content).insertBookmark(bookmarkName(id));
        at++;
        return;
      }
    }
  });
}

/** Set once Word refuses its Bibliography style, so later rewrites skip the try. */
let bibliographyStyleRefused = false;

/**
 * Puts the entries in Word's own Bibliography style, so the document's theme
 * and any template that restyles it apply. Word on the web has no such style
 * and refuses it (InvalidArgument on Paragraph.styleBuiltIn), failing the
 * whole batch; so it goes in a batch of its own, and where refused the
 * entries keep the body's style with the indents set after.
 */
async function styleEntries(ctx: Word.RequestContext, entries: Word.Paragraph[]) {
  if (bibliographyStyleRefused || entries.length === 0) return;
  entries.forEach((p) => {
    p.styleBuiltIn = "Bibliography";
  });
  try {
    await ctx.sync();
  } catch {
    bibliographyStyleRefused = true;
  }
}

/** For tests: forget that Word refused the Bibliography style. */
export function resetBibliographyStyle() {
  bibliographyStyleRefused = false;
}

/**
 * An entry's HTML as inline content. citeproc wraps each entry in a div
 * (class csl-entry), and a numbered style's label and text in divs of their
 * own; a div inside a <p> is not HTML, so a parser closes the <p> before it
 * and Word gets empty paragraphs between the entries, which it then merges
 * or drops, and the indents set on them land nowhere. The divs become spans,
 * a space between neighbours ("[1] Alpha.").
 */
export function inlineEntryHtml(html: string): string {
  const t = document.createElement("template");
  t.innerHTML = html;
  for (const div of Array.from(t.content.querySelectorAll("div"))) {
    const span = document.createElement("span");
    span.append(...Array.from(div.childNodes));
    if (div.nextSibling) span.append(" ");
    div.replaceWith(span);
  }
  return t.innerHTML.trim();
}

function bibliographyHtml(b: Bibliography): string {
  // citeproc's HTML is already sanitised to a handful of inline tags.
  const entries = b.html.length ? b.html.map(inlineEntryHtml) : b.text.map(escapeHtml);
  if (entries.length === 0) return "<p>(No citations yet.)</p>";
  return entries.map((e) => `<p>${e}</p>`).join("");
}

const HANGING_INDENT = 36;
const ENTRY_SPACE_AFTER = 6;

/** Whether the entries are laid out as writeBibliography lays them out. */
function entriesLaidOut(entries: Word.Paragraph[], hanging: boolean): boolean {
  const near = (a: number, b: number) => Math.abs((a ?? 0) - b) < 0.5;
  const indent = hanging ? HANGING_INDENT : 0;
  return entries
    .filter((p) => (p.text ?? "").trim() !== "")
    .every((p) => near(p.leftIndent, indent) && near(p.firstLineIndent, -indent) && near(p.spaceAfter, ENTRY_SPACE_AFTER));
}

/** Whether two texts match once whitespace (Word's paragraph marks) is ignored. */
function sameText(a: string | undefined, b: string): boolean {
  const squash = (t: string) => t.replace(/\s+/g, "");
  return typeof a === "string" && squash(b).length > 0 && squash(a) === squash(b);
}

function escapeHtml(s: string): string {
  return s.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]!);
}

function tokenKey(): string {
  // Word on the web partitions storage per embedding site; the key keeps
  // one partition's token from being read as another's.
  let partition = "";
  try {
    partition = Office.context.partitionKey ?? "";
  } catch {
    // Office not ready: no partition.
  }
  return partition ? `${partition}${TOKEN_KEY}` : TOKEN_KEY;
}

export const wordHost: DocHost = {
  name: "word",

  get supportsNotes() {
    return notesSupported() && !notesRefused;
  },

  get notesHint() {
    return notesRefused
      ? "This version of Word can't put citations in footnotes. Open the document in the Word app for Windows or Mac to use a footnote style."
      : "Footnote styles need Word 2021, Microsoft 365 or Word on the web.";
  },

  get supportsLinks() {
    return linksSupported();
  },

  get returnsFocus() {
    return focusSupported();
  },

  async loadData(opts) {
    const settings = Office.context.document.settings;
    if (opts?.fresh) {
      // Re-read what a co-author saved since the pane opened. Hosts without
      // it simply keep the copy they have.
      await settingsCall((cb) => settings.refreshAsync(cb)).catch(() => {});
    }
    const raw = settings.get(SETTINGS_KEY) as string | null;
    if (!raw) return null;
    try {
      return JSON.parse(raw) as StoredData;
    } catch {
      return null;
    }
  },

  async saveData(data) {
    const settings = Office.context.document.settings;
    settings.set(SETTINGS_KEY, JSON.stringify(data));
    await settingsCall((cb) => settings.saveAsync(cb));
  },

  listCitations() {
    return Word.run(async (ctx) =>
      (await findCitations(ctx)).map((c): CitationMark => (c.note ? { id: c.id, note: c.note } : { id: c.id })),
    );
  },

  insertCitation(clusterId, text, opts) {
    return Word.run(async (ctx) => {
      const { at, inNote, inText } = await insertionPoint(ctx);
      // In a footnote already, the citation goes in it at the cursor.
      if (opts?.note && !inNote) {
        try {
          const footnote = at.insertFootnote("");
          const range = footnote.body.paragraphs.getFirst().getRange(Word.RangeLocation.start);
          // The note opens with the citation: a spacer in front keeps a caret
          // there out of it (see below).
          const lead = range.insertText(CARET_SPACER, Word.InsertLocation.after);
          const cc = makeCitation(lead.insertText(text.text, Word.InsertLocation.after), clusterId);
          await keepFormatting(ctx, cc, text);
          footnote.reference.getRange(Word.RangeLocation.after).select();
          await ctx.sync();
        } catch (err) {
          if (!isRefusal(err)) throw err;
          notesRefused = true;
          throw new Error(NOTES_REFUSED_INSERT);
        }
      } else {
        const start = inText && needsSpaceBefore(await charBefore(ctx, at), text.html)
          ? at.insertText(" ", Word.InsertLocation.after)
          : at;
        // The caret must end up outside the locked control, or every
        // keystroke is refused. Neither the point "after" the control nor
        // text inserted "after" it will do: at the end of a paragraph Word
        // treats both as the control's closing edge, i.e. inside it. So an
        // invisible character goes in as plain text first, and only the
        // citation's own text is then wrapped in the control; the caret
        // goes behind that character, which no control holds.
        // The opening edge is the same trap: at the start of a paragraph,
        // or arriving with the arrow keys, a caret right before the control
        // is inside it. So another such character goes in front.
        const lead = start.insertText(CARET_SPACER, Word.InsertLocation.after);
        const cited = lead.insertText(text.text, Word.InsertLocation.after);
        const spacer = cited.insertText(CARET_SPACER, Word.InsertLocation.after);
        const cc = makeCitation(cited, clusterId);
        await keepFormatting(ctx, cc, text);
        spacer.select(Word.SelectionMode.end);
        // The renumbering that follows rewrites citations, which can move
        // the caret; restoreCaret puts it back behind the spacer.
        ctx.trackedObjects.add(spacer);
        caretSpacer = spacer;
      }
      await ctx.sync();
    });
  },

  async restoreCaret() {
    const spacer = caretSpacer;
    caretSpacer = null;
    if (spacer) {
      await Word.run(spacer, async (ctx) => {
        ctx.trackedObjects.remove(spacer);
        spacer.select(Word.SelectionMode.end);
        await ctx.sync();
      }).catch(() => {
        // The spacer was deleted meanwhile (an undo): nothing to go behind.
      });
    }
    return Word.run(async (ctx) => {
      const parent = ctx.document.getSelection().parentContentControlOrNullObject;
      parent.load("tag");
      await ctx.sync();
      await focusDocument(ctx);
      return parent.isNullObject || !clusterOf(parent);
    });
  },

  setCitationTexts(texts) {
    return Word.run(async (ctx) => {
      const found = await findCitations(ctx, "items/tag,items/text,items/font/name,items/font/size,items/font/color", false);
      // Where links are possible, what each citation links to now, so one
      // turned on or off (or pointing elsewhere) is rewritten too.
      const current = linksSupported()
        ? found.map((c) => {
            const range = c.cc.getRange(Word.RangeLocation.content);
            range.load("hyperlink");
            return range;
          })
        : null;
      if (current) await ctx.sync();
      found.forEach((c, i) => {
        const t = texts[c.id];
        if (!t) return;
        const want = t.link ? `#${bookmarkName(t.link)}` : "";
        const has = current?.[i].hyperlink ?? "";
        // Untouched citations are left alone: rewriting each on every sync
        // would mark them all as changed for co-authors and track changes.
        if (c.cc.text === t.text && (!current || has === want)) return;
        rewrite(c.cc, t, { name: c.cc.font?.name, size: c.cc.font?.size, color: c.cc.font?.color });
      });
      await ctx.sync();
    });
  },

  hasBibliography() {
    return Word.run(async (ctx) => {
      const found = ctx.document.contentControls.getByTag(BIB_TAG);
      found.load("items");
      await ctx.sync();
      return found.items.length > 0;
    });
  },

  writeBibliography(bibliography, create, opts?: BibliographyOptions) {
    return Word.run(async (ctx) => {
      const found = ctx.document.contentControls.getByTag(BIB_TAG);
      found.load("items/text");
      await ctx.sync();
      let cc = found.items[0];
      // Unchanged text is left alone: rewriting and restyling every entry
      // is the slowest step of an insert, and most inserts cite a paper the
      // bibliography already lists.
      // A bibliography an earlier version wrote without its indents is
      // rewritten once, though its text is the same.
      if (cc && !opts?.force && sameText(cc.text, [opts?.heading ?? "", ...bibliography.text].join(""))) {
        const current = cc.paragraphs;
        current.load("items/text,items/leftIndent,items/firstLineIndent,items/spaceAfter");
        await ctx.sync();
        if (entriesLaidOut(current.items.slice(opts?.heading ? 1 : 0), bibliography.hangingIndent)) return true;
      }
      if (!cc) {
        if (!create) return false;
        const selection = ctx.document.getSelection();
        const parent = selection.parentContentControlOrNullObject;
        parent.load("tag");
        await ctx.sync();
        // After the paragraph holding the cursor, so it never lands inside
        // a citation.
        const anchor = parent.isNullObject ? selection : parent.getRange(Word.RangeLocation.whole);
        const paragraph = anchor.paragraphs.getLast().insertParagraph("", Word.InsertLocation.after);
        cc = paragraph.insertContentControl();
        cc.tag = BIB_TAG;
        cc.title = "Bibliography";
      }
      cc.cannotEdit = false;
      cc.insertHtml(bibliographyHtml(bibliography), Word.InsertLocation.replace);
      if (opts?.heading) cc.insertParagraph(opts.heading, Word.InsertLocation.start);
      const paragraphs = cc.paragraphs;
      paragraphs.load("items/text");
      await ctx.sync();
      const entries = paragraphs.items.slice(opts?.heading ? 1 : 0);
      await styleEntries(ctx, entries);
      if (opts?.heading) paragraphs.items[0].styleBuiltIn = "Heading1";
      entries.forEach((p) => {
        p.leftIndent = bibliography.hangingIndent ? HANGING_INDENT : 0;
        p.firstLineIndent = bibliography.hangingIndent ? -HANGING_INDENT : 0;
        p.spaceAfter = ENTRY_SPACE_AFTER;
      });
      if (opts?.links && linksSupported()) bookmarkEntries(entries, bibliography);
      cc.cannotEdit = true;
      await ctx.sync();
      return true;
    });
  },

  renameCitations(renames) {
    return Word.run(async (ctx) => {
      const all = await findCitations(ctx);
      for (const r of renames) {
        const c = all[r.index];
        if (c) c.cc.tag = CITE_TAG + r.id;
      }
      await ctx.sync();
    });
  },

  convertCitations(toNotes) {
    return Word.run(async (ctx) => {
      const all = await findCitations(ctx, "items/tag,items/text", false);
      if (toNotes) {
        // Each citation is unlocked before its footnote goes in: Word on the
        // web refuses (NotAllowed) a footnote at the edge of a locked
        // control. The mark goes after the control, which is then removed.
        const toNote = (c: FoundCitation) => {
          c.cc.cannotEdit = false;
          c.cc.cannotDelete = false;
          const footnote = c.cc.getRange(Word.RangeLocation.after).insertFootnote("");
          const start = footnote.body.paragraphs.getFirst().getRange(Word.RangeLocation.start);
          makeCitation(start.insertText(c.cc.text, Word.InsertLocation.after), c.id);
          c.cc.delete(false);
        };
        const inText = all.filter((c) => !c.footnote);
        if (inText.length === 0) return;
        // The first goes alone: a Word that cannot do it at all fails it
        // with the document untouched, not half its citations in notes.
        toNote(inText[0]);
        try {
          await ctx.sync();
        } catch (err) {
          if (!isRefusal(err)) throw err;
          notesRefused = true;
          // Put the lock back, in case Word unlocked it before refusing.
          inText[0].cc.cannotEdit = true;
          inText[0].cc.cannotDelete = false;
          await ctx.sync().catch(() => {});
          throw new Error(NOTES_REFUSED);
        }
        inText.slice(1).forEach(toNote);
      } else {
        // Each footnote that holds citations goes back into the text at its
        // mark, one citation after another.
        const byNote = new Map<Word.NoteItem, FoundCitation[]>();
        for (const c of all) if (c.footnote) byNote.set(c.footnote, [...(byNote.get(c.footnote) ?? []), c]);
        const bodies = new Map([...byNote.keys()].map((f) => {
          f.body.load("text");
          return [f, f.body] as const;
        }));
        await ctx.sync();
        for (const [footnote, cites] of byNote) {
          let at = footnote.reference.getRange(Word.RangeLocation.after);
          for (const c of cites) {
            const space = at.insertText(" ", Word.InsertLocation.after);
            const range = space.getRange(Word.RangeLocation.after).insertText(c.cc.text, Word.InsertLocation.after);
            // After the control: the text's own end is inside it, and the
            // next citation would be written into this one.
            at = makeCitation(range, c.id).getRange(Word.RangeLocation.after);
          }
          // A footnote with words of its own besides the citations stays;
          // only the citations leave it.
          if (sameText(bodies.get(footnote)!.text, cites.map((c) => c.cc.text).join(""))) {
            footnote.delete();
          } else {
            for (const c of cites) {
              c.cc.cannotEdit = false;
              c.cc.cannotDelete = false;
              c.cc.delete(false);
            }
          }
        }
      }
      await ctx.sync();
    });
  },

  citationAtCursor() {
    return Word.run(async (ctx) => {
      const parent = ctx.document.getSelection().parentContentControlOrNullObject;
      parent.load("tag");
      await ctx.sync();
      return parent.isNullObject ? null : clusterOf(parent);
    });
  },

  selectCitation(clusterId) {
    return Word.run(async (ctx) => {
      const found = (await findCitations(ctx)).find((c) => c.id === clusterId);
      if (!found) throw new Error("That citation is no longer in the document.");
      found.cc.select(Word.SelectionMode.select);
      await ctx.sync();
    });
  },

  unlinkCitations() {
    return Word.run(async (ctx) => {
      const bib = ctx.document.contentControls.getByTag(BIB_TAG);
      bib.load("items");
      const all = await findCitations(ctx, "items/tag", false);
      for (const cc of [...all.map((c) => c.cc), ...bib.items]) {
        cc.cannotEdit = false;
        cc.cannotDelete = false;
        cc.delete(true); // keep the text, drop the control
      }
      await ctx.sync();
    });
  },

  onSelectionChange(cb) {
    const handler = () => cb();
    try {
      Office.context.document.addHandlerAsync(Office.EventType.DocumentSelectionChanged, handler);
    } catch {
      return () => {};
    }
    return () => {
      try {
        Office.context.document.removeHandlerAsync(Office.EventType.DocumentSelectionChanged, { handler });
      } catch {
        // The pane is closing.
      }
    };
  },

  openUrl(url) {
    // A link followed inside the pane would replace the add-in; Word opens
    // this in the person's browser instead.
    try {
      Office.context.ui.openBrowserWindow(url);
    } catch {
      window.open(url, "_blank", "noopener");
    }
  },

  signIn() {
    return new Promise<string>((resolve, reject) => {
      Office.context.ui.displayDialogAsync(
        `${window.location.origin}${CONNECT_PATH}`,
        { height: 70, width: 35, promptBeforeOpen: false },
        (result) => {
          if (result.status !== Office.AsyncResultStatus.Succeeded) {
            reject(new Error(result.error.code === 12007 ? "A sign-in window is already open." : "Word could not open the sign-in window."));
            return;
          }
          const dialog = result.value;
          dialog.addEventHandler(Office.EventType.DialogMessageReceived, (arg) => {
            const message = "message" in arg ? parseDialogMessage(arg.message, arg.origin) : null;
            if (!message) return;
            dialog.close();
            if (message.type === "key") resolve(message.token);
            else reject(new Error((message.type === "error" && message.text) || "Sign-in was cancelled."));
          });
          dialog.addEventHandler(Office.EventType.DialogEventReceived, () => {
            // 12006: the person closed the window.
            reject(new Error("Sign-in was cancelled."));
          });
        },
      );
    });
  },

  async getToken() {
    try {
      return localStorage.getItem(tokenKey());
    } catch {
      return null;
    }
  },

  // The key belongs to the person, not the document: it must never be saved
  // into the file, where it would travel to everyone the file is sent to.
  async setToken(token) {
    try {
      if (token) localStorage.setItem(tokenKey(), token);
      else localStorage.removeItem(tokenKey());
    } catch {
      // Storage blocked: the key lasts for this session only.
    }
  },
};

export type DialogMessage =
  | { type: "key"; token: string }
  | { type: "error"; text: string }
  /** The person confirmed a ribbon command that asks first (Unlink Citations). */
  | { type: "confirm" };

/** A message from the sign-in dialog, accepted only from this origin. */
export function parseDialogMessage(raw: string, origin: string | undefined, self = window.location.origin): DialogMessage | null {
  // Older Office builds do not report an origin; the dialog can only have
  // been opened on our own page, which is what Office checks itself.
  if (origin && origin !== self) return null;
  try {
    const m = JSON.parse(raw) as Partial<DialogMessage>;
    if (m.type === "key" && typeof m.token === "string" && m.token.startsWith("ext_")) return { type: "key", token: m.token };
    if (m.type === "error") return { type: "error", text: typeof m.text === "string" ? m.text : "" };
    if (m.type === "confirm") return { type: "confirm" };
  } catch {
    // Not ours.
  }
  return null;
}
