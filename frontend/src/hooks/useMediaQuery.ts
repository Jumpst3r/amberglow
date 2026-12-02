import { useEffect, useState } from "react";

/** The phone layout breakpoint — matches the CSS layer in `12-mobile.css`.
 *
 * A phone held sideways is still a phone: 844×390 is wider than the
 * breakpoint, but a desktop table on a 390px-tall touchscreen was cramped and
 * lost the tab bar. A short, coarse-pointer viewport gets the phone layout too.
 * Every phone block in the stylesheets uses this same query. */
export const PHONE_QUERY = "(max-width: 767.98px), (max-height: 500px) and (pointer: coarse)";

/**
 * Re-renders when a media query flips.
 *
 * For layout that CSS can express, keep it in CSS. This is for the cases
 * where the two layouts are different *controls* rather than the same
 * controls at a different size: the library toolbar puts four facet pills
 * and a sort menu in the bar on a desktop and a single sheet trigger on a
 * phone, and rendering both and hiding one leaves duplicate dialogs, two
 * sets of state and two things a screen reader can find.
 */
export function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState(
    () => typeof window !== "undefined"
      && typeof window.matchMedia === "function"
      && window.matchMedia(query).matches,
  );

  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const mq = window.matchMedia(query);
    const onChange = () => setMatches(mq.matches);
    // The query may have changed between the first render and this effect.
    onChange();
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, [query]);

  return matches;
}

/** True on a phone-sized viewport. */
export function useIsPhone(): boolean {
  return useMediaQuery(PHONE_QUERY);
}

export default useMediaQuery;
