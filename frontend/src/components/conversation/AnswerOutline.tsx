import { useEffect, useState, type RefObject } from "react";

interface Entry {
  el: HTMLElement;
  text: string;
  /** A question (the first or a follow-up), or a section of an answer. */
  kind: "turn" | "section";
}

/** The margin beside the answer (past the column's padding) the outline needs. */
const OUTLINE_ROOM = 10 * 16;
/** The sticky bar over the column, and a little air under it. */
const READ_LINE = 96;

/** The sections an answer has, in page order, as the outline lists them. */
function scan(root: HTMLElement): Entry[] {
  const turns = root.querySelectorAll<HTMLElement>(".conversation-query");
  // The top level an answer uses: most write ## sections, a few only ###.
  const level = root.querySelector(".answer-text h2") ? "h2" : "h3";
  const entries: Entry[] = [];
  for (const el of root.querySelectorAll<HTMLElement>(`.conversation-query, .answer-text ${level}`)) {
    const isTurn = el.classList.contains("conversation-query");
    const text = (isTurn ? el.dataset.question : el.textContent)?.trim();
    if (!text) continue;
    // A single question needs no entry of its own: the outline is its answer's.
    if (isTurn && turns.length < 2) continue;
    entries.push({ el, text, kind: isTurn ? "turn" : "section" });
  }
  return entries;
}

/**
 * The answer's sections in the empty margin beside it, on a screen wide
 * enough to have one: where the reader is lit, and each one a jump. With
 * follow-ups, each question heads its own answer's sections.
 */
/** Whether the column is its own scroller, rather than the window. */
function scrollsItself(el: HTMLElement): boolean {
  return el.scrollHeight > el.clientHeight + 1 && /auto|scroll/.test(getComputedStyle(el).overflowY);
}

export default function AnswerOutline({ rootRef }: { rootRef: RefObject<HTMLElement | null> }) {
  const [entries, setEntries] = useState<Entry[]>([]);
  const [current, setCurrent] = useState(0);
  const [room, setRoom] = useState(false);

  // The headings, read again as an answer streams in or a follow-up lands.
  useEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    let timer = 0;
    const read = () => {
      window.clearTimeout(timer);
      timer = window.setTimeout(() => setEntries(scan(root)), 150);
    };
    read();
    const mo = new MutationObserver(read);
    mo.observe(root, { childList: true, subtree: true, characterData: true });
    return () => { mo.disconnect(); window.clearTimeout(timer); };
  }, [rootRef]);

  // Whether the margin beside the answer is wide enough to hold it.
  useEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    const measure = () => {
      const answer = root.querySelector<HTMLElement>(".conversation-answer, .conversation-query");
      if (!answer) { setRoom(false); return; }
      const pad = parseFloat(getComputedStyle(root).paddingLeft) || 0;
      setRoom(answer.getBoundingClientRect().left - root.getBoundingClientRect().left - pad >= OUTLINE_ROOM);
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(root);
    return () => ro.disconnect();
  }, [rootRef, entries.length]);

  // The section being read: the last whose heading has passed the bar.
  useEffect(() => {
    const root = rootRef.current;
    if (!root || entries.length === 0) return;
    let frame = 0;
    const update = () => {
      frame = 0;
      const own = scrollsItself(root);
      const line = (own ? root.getBoundingClientRect().top : 0) + READ_LINE;
      let at = 0;
      entries.forEach((e, i) => { if (e.el.getBoundingClientRect().top <= line) at = i; });
      // At the very end, the last section is the one on screen.
      const atEnd = own
        ? root.scrollTop + root.clientHeight >= root.scrollHeight - 2
        : window.scrollY + window.innerHeight >= document.documentElement.scrollHeight - 2;
      if (atEnd) {
        const bottom = own ? root.getBoundingClientRect().bottom : window.innerHeight;
        entries.forEach((e, i) => { if (i > at && e.el.getBoundingClientRect().top < bottom) at = i; });
      }
      setCurrent(at);
    };
    const onScroll = () => { if (!frame) frame = requestAnimationFrame(update); };
    update();
    // The column scrolls itself, or (stacked, or inside the public site's
    // chrome) the window does: listen to both.
    document.addEventListener("scroll", onScroll, { capture: true, passive: true });
    return () => { document.removeEventListener("scroll", onScroll, { capture: true }); cancelAnimationFrame(frame); };
  }, [rootRef, entries]);

  const sections = entries.filter((e) => e.kind === "section").length;
  if (!room || sections < 2) return null;

  const jump = (el: HTMLElement) => {
    const root = rootRef.current;
    if (!root) return;
    const margin = parseFloat(getComputedStyle(el).scrollMarginTop) || 0;
    const behavior = window.matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth";
    if (scrollsItself(root)) {
      root.scrollTo({ top: root.scrollTop + el.getBoundingClientRect().top - root.getBoundingClientRect().top - margin, behavior });
    } else {
      window.scrollTo({ top: window.scrollY + el.getBoundingClientRect().top - margin, behavior });
    }
  };

  return (
    <nav className="answer-outline" aria-label="On this page">
      <ol className="answer-outline__list">
        {entries.map((e, i) => (
          <li key={i} className={`answer-outline__item answer-outline__item--${e.kind}`}>
            <button
              type="button"
              className={i === current ? "is-current" : undefined}
              aria-current={i === current ? "location" : undefined}
              onClick={() => jump(e.el)}
              title={e.text}
            >
              {e.text}
            </button>
          </li>
        ))}
      </ol>
    </nav>
  );
}
