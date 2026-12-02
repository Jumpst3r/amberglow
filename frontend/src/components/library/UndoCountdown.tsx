import { useEffect, useState } from "react";

/** The current time, re-read every intervalMs while mounted. */
function useNow(intervalMs: number): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const id = window.setInterval(() => setNow(Date.now()), intervalMs);
    return () => window.clearInterval(id);
  }, [intervalMs]);
  return now;
}

/**
 * The ticking parts of an undo tray. Each owns its own clock, so the countdown
 * re-renders a span and a bar instead of the whole library page ten times a
 * second, which is what a clock held by the page used to do.
 */
export function UndoRemaining({ expiresAt }: { expiresAt: number }) {
  const now = useNow(250);
  return (
    <span className="document-delete-tray__remaining">
      Undo for {Math.ceil(Math.max(0, expiresAt - now) / 1000)}s
    </span>
  );
}

export function UndoBar({ expiresAt, totalMs }: { expiresAt: number; totalMs: number }) {
  const now = useNow(100);
  const pct = Math.max(0, Math.min(100, ((expiresAt - now) / totalMs) * 100));
  return (
    <div className="importing-tray__bar" aria-hidden="true">
      <span className="importing-tray__bar-fill document-delete-tray__bar-fill" style={{ width: `${pct}%` }} />
    </div>
  );
}
