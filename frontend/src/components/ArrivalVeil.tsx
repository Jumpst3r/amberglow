import { useEffect, useRef, useState } from "react";
import LoginShell from "./LoginShell";

interface Props {
  /** "signin": back from the provider, already approved. "approved": the
   *  waiting screen has just been let through. */
  kind: "signin" | "approved";
  /** The page underneath has something real to show. */
  ready: boolean;
  onDone: () => void;
}

/** Shown at least this long, so the frame registers instead of flickering. */
const MIN_MS = { signin: 800, approved: 1100 } as const;
/** Never held longer than this, whatever the page underneath is doing. */
const MAX_MS = 2500;
/** Matches the leave animation in LoginPage.css (.arrival-veil--out). */
const OUT_MS = 650;

/**
 * The step from the sign-in screens into the app, as one motion.
 *
 * Signing in ends on a page load (the provider redirects back), and approval
 * ends on a state change; either way the app used to appear in one frame,
 * mid-load. This keeps the sign-in page's frame — the blurred picture of the
 * library and the brand — over the app while its first data arrives, then
 * dissolves it, so the picture of a library resolves into the reader's own.
 */
export default function ArrivalVeil({ kind, ready, onDone }: Props) {
  const [leaving, setLeaving] = useState(false);
  const mountedAt = useRef(Date.now());
  const done = useRef(onDone);
  done.current = onDone;

  useEffect(() => {
    if (leaving) return;
    const elapsed = Date.now() - mountedAt.current;
    const wait = ready ? Math.max(0, MIN_MS[kind] - elapsed) : Math.max(0, MAX_MS - elapsed);
    let raf = 0;
    let poll = 0;
    // The data being in is not the page being drawn: the routed page may still
    // be showing its loading outline (RouteFallback, or a list's own skeleton),
    // and dissolving the veil onto that reads as a flicker as the real page
    // swaps in. Hold until nothing in the content area reports itself busy,
    // then one more frame so the swap has painted. MAX_MS still bounds it.
    const busy = () => !!document.querySelector(".app-content [aria-busy='true']");
    const release = () => {
      raf = requestAnimationFrame(() => { raf = requestAnimationFrame(() => setLeaving(true)); });
    };
    const settle = () => {
      if (ready && busy() && Date.now() - mountedAt.current < MAX_MS) poll = window.setTimeout(settle, 50);
      else release();
    };
    const t = window.setTimeout(settle, wait);
    return () => { window.clearTimeout(t); window.clearTimeout(poll); cancelAnimationFrame(raf); };
  }, [ready, kind, leaving]);

  useEffect(() => {
    if (!leaving) return;
    const reduced = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
    // Fallback only: the veil normally goes on its own animationend, so it is
    // never removed a frame before the fade has actually reached its end.
    const t = window.setTimeout(() => done.current(), reduced ? 0 : OUT_MS + 150);
    return () => window.clearTimeout(t);
  }, [leaving]);

  return (
    <div className={`arrival-veil arrival-veil--${kind}${leaving ? " arrival-veil--out" : ""}`} aria-hidden={leaving}
      onAnimationEnd={(e) => { if (leaving && e.target === e.currentTarget) done.current(); }}
    >
      <LoginShell staticBrand footer={null}>
        {kind === "approved" ? (
          <div className="auth-card arrival-veil__card" role="status">
            <h1 className="auth-card__title">You’re approved</h1>
            <p className="auth-card__body">Opening your library…</p>
          </div>
        ) : (
          <p className="arrival-veil__note" role="status">Opening your library…</p>
        )}
      </LoginShell>
    </div>
  );
}
