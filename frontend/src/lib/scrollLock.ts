/**
 * Holds the page still behind a sheet. Counted, since sheets open over one
 * another: the page moves again once the last of them has let go.
 */
let holds = 0;

export function lockPageScroll(): () => void {
  holds += 1;
  document.documentElement.classList.add("scroll-locked");
  let held = true;
  return () => {
    if (!held) return;
    held = false;
    holds -= 1;
    if (holds === 0) document.documentElement.classList.remove("scroll-locked");
  };
}
