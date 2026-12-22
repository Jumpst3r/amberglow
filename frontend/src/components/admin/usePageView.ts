import { useSearchParams } from "react-router-dom";

/** The view a page made of several is showing (`?view=storage`); the first is
 *  the default. Other choices in the URL, such as the time window, are kept. */
export function usePageView<T extends string>(views: readonly T[]): [T, (v: T) => void] {
  const [params, setParams] = useSearchParams();
  const raw = params.get("view");
  const set = (v: T) =>
    setParams((prev) => {
      const next = new URLSearchParams(prev);
      if (v === views[0]) next.delete("view");
      else next.set("view", v);
      return next;
    });
  return [views.find((v) => v === raw) ?? views[0], set];
}
