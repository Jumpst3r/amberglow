/**
 * A transient message at the foot of the screen, for outcomes that happen
 * outside any surface that could show them: a download that was started from a
 * menu which has since closed, an import that finished in the background.
 *
 * Plain DOM rather than a component, so the menus and library rows that start
 * those actions don't each need somewhere to mount one. One message at a time:
 * a new one replaces the last.
 */
let current: HTMLElement | null = null;
let timer = 0;

export function showAnnoToast(message: string, options: { tone?: "info" | "error"; busy?: boolean; duration?: number } = {}): void {
  if (typeof document === "undefined") return;
  const { tone = "info", busy = false, duration = busy ? 60_000 : 4200 } = options;
  window.clearTimeout(timer);
  current?.remove();
  const el = document.createElement("div");
  el.className = `anno-toast anno-toast--message${tone === "error" ? " anno-toast--error" : ""}`;
  el.setAttribute("role", tone === "error" ? "alert" : "status");
  if (busy) {
    const spinner = document.createElement("span");
    spinner.className = "anno-spinner";
    spinner.setAttribute("aria-hidden", "true");
    el.append(spinner);
  }
  const text = document.createElement("span");
  text.className = "anno-toast__text";
  text.textContent = message;
  el.append(text);
  document.body.append(el);
  current = el;
  timer = window.setTimeout(() => { el.remove(); if (current === el) current = null; }, duration);
}
