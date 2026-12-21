import { useLayoutEffect, useRef, type ReactNode } from "react";
import { hosted } from "../ext";
import { useDarkTheme } from "./about/landingNav";
import "./About.css";

/**
 * The public site's top bar and footer (ext.tsx: SiteBar, SiteFooter) around
 * a page a signed-out visitor reads, so every public page has the same way
 * around. Without a public site it renders the page alone.
 *
 * The bar and footer sit in `.lp` boxes of their own (display: contents) so
 * the site's element defaults reach them and not the page between. The bar
 * sticks to the window; how much of it stays on screen is published as
 * `--public-bar-h` for a page that pins something of its own under it.
 */
export default function PublicChrome({ show = true, children }: { show?: boolean; children: ReactNode }) {
  const dark = useDarkTheme();
  const rootRef = useRef<HTMLDivElement>(null);
  const on = show && !!hosted.SiteBar;

  useLayoutEffect(() => {
    const root = rootRef.current;
    const bar = root?.querySelector<HTMLElement>(".public-chrome__top > :not(.lp-skip)");
    if (!root || !bar) return;
    const measure = () => {
      // A bar that sticks with a negative top leaves only part of itself.
      const top = parseFloat(getComputedStyle(bar).top) || 0;
      root.style.setProperty("--public-bar-h", `${Math.max(0, bar.offsetHeight + Math.min(0, top))}px`);
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(bar);
    window.addEventListener("resize", measure);
    return () => { ro.disconnect(); window.removeEventListener("resize", measure); };
  }, [on]);

  if (!on || !hosted.SiteBar) return <>{children}</>;
  return (
    <div ref={rootRef} className="public-chrome">
      <div className="lp public-chrome__top">
        <a className="lp-skip" href="#main">Skip to content</a>
        <hosted.SiteBar dark={dark} />
      </div>
      <div id="main" className="public-chrome__main">{children}</div>
      {hosted.SiteFooter && (
        <div className="lp public-chrome__foot">
          <hosted.SiteFooter />
        </div>
      )}
    </div>
  );
}
