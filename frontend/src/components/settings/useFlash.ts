import { useCallback, useEffect, useRef, useState } from "react";

export type Tone = "ok" | "error";

export interface Flash {
  /** Which control the message belongs to. */
  at: string;
  tone: Tone;
  text: string;
}

/** How long a confirmation stays up before it stops being news. */
const FLASH_MS = 4000;

/**
 * One message at a time, tied to the control that caused it.
 *
 * A confirmation clears itself; an error stays until the next action, because
 * a failure that vanishes on a timer is a failure nobody read.
 */
export function useFlash(): { flash: Flash | null; say: (at: string, tone: Tone, text: string) => void; clear: () => void } {
  const [flash, setFlash] = useState<Flash | null>(null);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);

  const clear = useCallback(() => {
    if (timer.current) clearTimeout(timer.current);
    timer.current = null;
    setFlash(null);
  }, []);

  const say = useCallback((at: string, tone: Tone, text: string) => {
    if (timer.current) clearTimeout(timer.current);
    timer.current = null;
    setFlash({ at, tone, text });
    if (tone === "ok") timer.current = setTimeout(() => setFlash(null), FLASH_MS);
  }, []);

  useEffect(() => () => { if (timer.current) clearTimeout(timer.current); }, []);

  return { flash, say, clear };
}
