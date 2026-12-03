import { useEffect, useRef, useState } from "react";

// Tracks document.visibilityState. Polling effects use this to pause work
// while the tab is hidden and refresh once when it becomes visible again.
export function useDocumentVisible(): boolean {
  const [visible, setVisible] = useState(() =>
    typeof document === "undefined" ? true : !document.hidden,
  );
  useEffect(() => {
    const onChange = () => setVisible(!document.hidden);
    document.addEventListener("visibilitychange", onChange);
    return () => document.removeEventListener("visibilitychange", onChange);
  }, []);
  return visible;
}

// setInterval wrapper where `delayMs = null` pauses the timer. The callback
// ref is kept fresh, so changing the delay does not require the caller to
// memoize the function.
export function useInterval(callback: () => void, delayMs: number | null) {
  const cbRef = useRef(callback);
  useEffect(() => {
    cbRef.current = callback;
  });
  useEffect(() => {
    if (delayMs == null) return;
    const id = setInterval(() => cbRef.current(), delayMs);
    return () => clearInterval(id);
  }, [delayMs]);
}
