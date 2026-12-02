import { useCallback, useEffect, useState, type MouseEvent, type RefObject } from "react";

/* Helpers shared by the public pages (the home page and the privacy policy). */

export function prefersReducedMotion(): boolean {
  return typeof window !== "undefined" && typeof window.matchMedia === "function"
    && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

/** Whether the page is in the dark theme, kept in step with the theme toggle. */
export function useDarkTheme(): boolean {
  const read = () => typeof document !== "undefined" && document.documentElement.classList.contains("theme-dark");
  const [dark, setDark] = useState(read);
  useEffect(() => {
    const obs = new MutationObserver(() => setDark(read()));
    obs.observe(document.documentElement, { attributes: true, attributeFilter: ["class"] });
    return () => obs.disconnect();
  }, []);
  return dark;
}

/**
 * The section crossing the middle of the screen, for a nav to mark.
 * `ids` are the sections' element ids in page order; pass a constant array.
 */
export function useActiveSection<T extends string>(ids: readonly T[]): T | null {
  const [active, setActive] = useState<T | null>(null);
  useEffect(() => {
    if (typeof IntersectionObserver === "undefined") return;
    const seen = new Set<string>();
    const obs = new IntersectionObserver((entries) => {
      for (const e of entries) {
        if (e.isIntersecting) seen.add(e.target.id); else seen.delete(e.target.id);
      }
      setActive(ids.find((id) => seen.has(id)) ?? null);
    }, { rootMargin: "-40% 0px -55% 0px" });
    for (const id of ids) {
      const el = document.getElementById(id);
      if (el) obs.observe(el);
    }
    return () => obs.disconnect();
  }, [ids]);
  return active;
}

/** Follow an in-page link smoothly, and keep the address in step. */
export function goToSection(e: MouseEvent<HTMLAnchorElement>, id: string) {
  if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  const el = document.getElementById(id);
  if (!el) return;
  e.preventDefault();
  el.scrollIntoView({ behavior: prefersReducedMotion() ? "auto" : "smooth", block: "start" });
  window.history.replaceState(window.history.state, "", `#${id}`);
}

export type EdgeFade = "none" | "start" | "end" | "both";

/**
 * Which edges of a sideways-scrolling strip have more behind them, for a fade
 * that says "there is more this way". Call `measure` from the strip's onScroll;
 * it is also run on mount and on resize.
 */
export function useEdgeFade(ref: RefObject<HTMLElement | null>): [EdgeFade, () => void] {
  const [fade, setFade] = useState<EdgeFade>("none");
  const measure = useCallback(() => {
    const el = ref.current;
    if (!el) return;
    const start = el.scrollLeft > 2;
    const end = el.scrollLeft + el.clientWidth < el.scrollWidth - 2;
    setFade(start && end ? "both" : start ? "start" : end ? "end" : "none");
  }, [ref]);
  useEffect(() => {
    measure();
    window.addEventListener("resize", measure);
    return () => window.removeEventListener("resize", measure);
  }, [measure]);
  return [fade, measure];
}

/** Keep the current link of a sideways-scrolling nav strip in view; back to the start when there is none. */
export function centerInStrip(strip: HTMLElement | null, link: HTMLElement | null) {
  if (!strip || strip.scrollWidth <= strip.clientWidth) return;
  const left = link ? link.offsetLeft - (strip.clientWidth - link.offsetWidth) / 2 : 0;
  strip.scrollTo({ left, behavior: prefersReducedMotion() ? "auto" : "smooth" });
}
