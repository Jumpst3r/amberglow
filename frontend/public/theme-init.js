// Applied before first paint to prevent a flash of the wrong theme / type.
// Mirrors the resolution in src/components/ThemeToggle.tsx: an explicit
// "light"/"dark" wins; a stored "system" follows the OS. With no saved
// preference, signed-in readers start in dark mode (the app's default,
// src/hooks/useThemePref.ts), while a signed-out visitor — someone meeting
// the public pages for the first time — gets the theme their OS asks for.
// Signed in is the server's readable "signed_in" cookie (see the boot shell
// below). Keep this in sync with src/components/ThemeToggle.tsx.
try {
  var stored = localStorage.getItem("theme");
  var osDark = typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-color-scheme: dark)").matches;
  var visitor = !/(?:^|;\s*)signed_in=1(?:;|$)/.test(document.cookie);
  var dark =
    stored === "dark" ||
    (stored === "system" && osDark) ||
    (stored !== "light" && stored !== "system" && (visitor ? osDark : true));
  if (dark) document.documentElement.classList.add("theme-dark");
} catch (e) {
  // A blocked storage read must not turn the product default into light mode.
  document.documentElement.classList.add("theme-dark");
}

// The status bar / URL bar is tinted from `<meta name="theme-color">`, and the
// pair in index.html is keyed on the OS preference alone — so an in-app choice
// that disagrees with the OS would show a cream bar over a dark app until the
// bundle loads. Correct it here, before the first paint. Writing the same value
// to both tags means whichever one's media query matches paints the right
// colour. src/lib/themeColor.ts takes over from here and keeps it in step.
try {
  var canvas = getComputedStyle(document.documentElement).getPropertyValue("--bg").trim()
    // The stylesheet is usually not parsed this early; these mirror --bg in
    // src/index.css and hold only until the app mounts. Keep them in sync.
    || (dark ? "#1a1715" : "#fafaf9");
  var bars = document.querySelectorAll('meta[name="theme-color"]');
  for (var i = 0; i < bars.length; i++) bars[i].setAttribute("content", canvas);
} catch (e) {
  /* no tags to write — the static ones in index.html still apply */
}

// Reading preferences for answer bodies. The maps below mirror
// src/lib/readingPrefs.ts — keep them in sync; anything unrecognised is simply
// skipped and the CSS fallback in App.css applies.
try {
  var prefs = JSON.parse(localStorage.getItem("answer-reading-prefs") || "null");
  if (prefs && typeof prefs === "object") {
    var fonts = {
      sans: "var(--font-body)",
      serif: '"Source Serif 4", "Iowan Old Style", Charter, "Bitstream Charter", Georgia, "Times New Roman", serif',
      hyperlegible: '"Atkinson Hyperlegible", var(--font-body)',
      mono: "var(--font-mono)",
    };
    var leadings = { compact: "1.5", normal: "1.7", relaxed: "1.9" };
    var measures = { narrow: "56ch", normal: "68ch", wide: "82ch" };
    var style = document.documentElement.style;
    // Own-property lookups only: a stored value of "toString" would otherwise
    // resolve to an inherited function and be written out as a CSS value.
    var has = function (map, key) {
      return typeof key === "string" && Object.prototype.hasOwnProperty.call(map, key);
    };
    if (has(fonts, prefs.font)) style.setProperty("--answer-font", fonts[prefs.font]);
    if (typeof prefs.size === "number" && prefs.size >= 14 && prefs.size <= 24) {
      style.setProperty("--answer-size", Math.round(prefs.size) + "px");
    }
    if (has(leadings, prefs.leading)) style.setProperty("--answer-leading", leadings[prefs.leading]);
    if (has(measures, prefs.measure)) style.setProperty("--answer-measure", measures[prefs.measure]);
    if (prefs.align === "justify" || prefs.align === "start") {
      style.setProperty("--answer-align", prefs.align);
      style.setProperty("--answer-hyphens", prefs.align === "justify" ? "auto" : "manual");
    }
  }
} catch (e) {
  /* corrupt or unavailable storage — fall back to the CSS defaults */
}

// The boot shell (index.html, #boot-shell). A returning reader who was signed
// in last time, on a screen wide enough for the sidebar, gets the outline of
// the app painted before the bundle runs; anyone else keeps the plain canvas,
// since a signed-out visit lands on the landing page and a phone has its own
// layout. Signed in means the server's readable "signed_in" cookie, which it
// sets and clears with the HttpOnly session cookie and which expires with it
// (backend/auth/oauth.go, setSessionCookie): a flag kept in localStorage
// outlived an expired session and painted the library over the landing page.
// The pin rule mirrors getInitialPinned in src/components/ConversationSidebar.tsx.
try {
  var phone = typeof window.matchMedia === "function" &&
    window.matchMedia("(max-width: 767.98px), (max-height: 500px) and (pointer: coarse)").matches;
  // Coming back from the sign-in provider: the app covers its first frames
  // with the sign-in page's own backdrop and fades that into the library
  // (src/components/ArrivalVeil.tsx), so the skeleton would only flash by.
  var arriving = false;
  try { arriving = sessionStorage.getItem("techno-rag:signing-in") !== null; } catch (e) { /* storage blocked */ }
  var signedIn = /(?:^|;\s*)signed_in=1(?:;|$)/.test(document.cookie);
  if (arriving) document.documentElement.classList.add("boot-arriving");
  // On a phone there is no shell to paint, so the launch splash (#boot-splash)
  // covers the wait instead: the app's mark, animated.
  if (phone && !arriving) document.documentElement.classList.add("boot-splash-on");
  if (signedIn && !phone && !arriving) {
    var root = document.documentElement;
    root.classList.add("boot-app");
    var pin = localStorage.getItem("sidebar-pinned");
    if (pin === "true" || (pin === null && window.innerWidth >= 1280)) root.classList.add("boot-pinned");
  }
} catch (e) {
  /* no storage — no shell, the canvas is still themed */
}
