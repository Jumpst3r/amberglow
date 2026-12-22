import { useEffect, useState, type RefObject } from "react";

/** A question this near the top (as a share of the window) starts the answer
 *  being read, though the end of the one before it still shows above. */
const READING_ZONE = 0.25;

/**
 * For the conversation's sticky bar: whether the column has scrolled at all
 * (the bar then gets its rule), and the question of the answer being read
 * once that question has gone up under the bar (the bar then shows it).
 * Questions are the column's `.conversation-query` blocks, which carry their
 * text in `data-question`.
 */
export function useQuestionInView(rootRef: RefObject<HTMLElement | null>, barRef: RefObject<HTMLElement | null>, ready: boolean) {
  // `last` keeps the question shown last, so it can fade out rather than vanish.
  const [state, setState] = useState<{ stuck: boolean; question: string | null; last: string | null }>({ stuck: false, question: null, last: null });

  useEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    let frame = 0;
    const update = () => {
      frame = 0;
      const line = (barRef.current?.getBoundingClientRect().bottom ?? root.getBoundingClientRect().top) + 1;
      let question: string | null = null;
      for (const q of root.querySelectorAll<HTMLElement>(".conversation-query")) {
        const box = q.getBoundingClientRect();
        if (box.top >= line + window.innerHeight * READING_ZONE) break;
        // This answer is the one being read; name it once its question is gone.
        question = box.bottom <= line ? q.dataset.question ?? null : null;
      }
      // The column scrolls itself beside the rail; stacked, the page scrolls it.
      const stuck = root.scrollTop > 1 || root.getBoundingClientRect().top < -1;
      setState((s) => (s.stuck === stuck && s.question === question ? s : { stuck, question, last: question ?? s.last }));
    };
    const onScroll = () => { if (!frame) frame = requestAnimationFrame(update); };
    update();
    // Captured on the document, so it hears whichever box is scrolling.
    document.addEventListener("scroll", onScroll, { capture: true, passive: true });
    window.addEventListener("resize", onScroll);
    return () => {
      document.removeEventListener("scroll", onScroll, { capture: true });
      window.removeEventListener("resize", onScroll);
      cancelAnimationFrame(frame);
    };
    // `ready`: the column exists only once the conversation has loaded.
  }, [rootRef, barRef, ready]);

  return state;
}
