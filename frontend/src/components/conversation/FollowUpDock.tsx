import { useLayoutEffect, useRef, type ReactNode } from "react";

/**
 * Where the composer rests. On a phone it is fixed above the tab bar, out of
 * the column's flow, so the column is told its height (`--dock-h`) and ends
 * that much later: the last line can always be read above it.
 */
export default function FollowUpDock({ className, children }: { className?: string; children: ReactNode }) {
  const ref = useRef<HTMLDivElement | null>(null);

  useLayoutEffect(() => {
    const dock = ref.current;
    const column = dock?.parentElement;
    if (!dock || !column) return;
    const measure = () => column.style.setProperty("--dock-h", `${Math.ceil(dock.offsetHeight)}px`);
    measure();
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure);
    observer?.observe(dock);
    return () => {
      observer?.disconnect();
      column.style.removeProperty("--dock-h");
    };
  }, []);

  return <div ref={ref} className={`followup-dock${className ? ` ${className}` : ""}`}>{children}</div>;
}
