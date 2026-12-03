import { useEffect, useRef, useState, useId } from "react";
import type { Mermaid } from "mermaid";
import { sanitizeMermaidCode } from "../lib/mermaidUtils";
import { sanitizeMermaidSvg } from "../lib/mermaidSvg";

interface MermaidThemeVars {
  background: string;
  primaryColor: string;
  primaryTextColor: string;
  primaryBorderColor: string;
  lineColor: string;
  secondaryColor: string;
  tertiaryColor: string;
  edgeLabelBackground: string;
  nodeBorder: string;
  clusterBkg: string;
  clusterBorder: string;
  titleColor: string;
  actorBorder: string;
  actorBkg: string;
  actorTextColor: string;
  actorLineColor: string;
  signalColor: string;
  signalTextColor: string;
  labelBoxBkgColor: string;
  labelBoxBorderColor: string;
  labelTextColor: string;
  loopTextColor: string;
  activationBorderColor: string;
  activationBkgColor: string;
  sequenceNumberColor: string;
  sectionBkgColor: string;
  altSectionBkgColor: string;
  sectionBkgColor2: string;
  taskBorderColor: string;
  taskBkgColor: string;
  activeTaskBorderColor: string;
  activeTaskBkgColor: string;
  gridColor: string;
  doneTaskBkgColor: string;
  doneTaskBorderColor: string;
  critBkgColor: string;
  critBorderColor: string;
  todayLineColor: string;
  fillType0: string;
  fillType1: string;
  fillType2: string;
  fillType3: string;
  fillType4: string;
  fillType5: string;
  fillType6: string;
  fillType7: string;
  xyChart: {
    backgroundColor: string;
    plotColorPalette: string;
  };
  pie1: string;
  pie2: string;
  pie3: string;
  pie4: string;
  pie5: string;
  pie6: string;
  pie7: string;
  pie8: string;
  pieTitleTextColor: string;
  pieSectionTextColor: string;
  pieLegendTextColor: string;
  pie1TextColor: string;
}

// Diagrams sit inside an answer, so they draw in the answer's ink rather than
// the interface accent: neutral stone nodes and edges, and the categorical
// collection palette (lib/collectionColors.ts) wherever a diagram needs to
// tell series apart. Amber stays reserved for what the reader can act on.
function getMermaidThemeVars(isDark: boolean): Partial<MermaidThemeVars> {
  if (isDark) {
    // steel, clay, olive, plum, petrol, brown, slate, mauve
    const cat = ["#9db5d9", "#e0a07c", "#bfc78a", "#d6a3cc", "#8fc0cc", "#cdb18f", "#a8b0bd", "#bfaecb"];
    return {
      background: "#1a1715",
      primaryColor: "#2a2623",
      primaryTextColor: "#ece9e4",
      primaryBorderColor: "#6b635c",
      lineColor: "#8a817a",
      secondaryColor: "#242120",
      tertiaryColor: "#201d1a",
      edgeLabelBackground: "#1a1715",
      nodeBorder: "#6b635c",
      clusterBkg: "#201d1a",
      clusterBorder: "#383230",
      titleColor: "#ece9e4",
      // Sequence diagram
      actorBorder: "#6b635c",
      actorBkg: "#2a2623",
      actorTextColor: "#ece9e4",
      actorLineColor: "#4d4642",
      signalColor: "#a89f96",
      signalTextColor: "#ece9e4",
      labelBoxBkgColor: "#2a2623",
      labelBoxBorderColor: "#383230",
      labelTextColor: "#ece9e4",
      loopTextColor: "#ece9e4",
      activationBorderColor: "#8a817a",
      activationBkgColor: "#34302b",
      sequenceNumberColor: "#1a1715",
      // Gantt
      sectionBkgColor: "#201d1a",
      altSectionBkgColor: "#1a1715",
      sectionBkgColor2: "#242120",
      taskBorderColor: cat[0],
      taskBkgColor: "#2c3a4f",
      activeTaskBorderColor: cat[1],
      activeTaskBkgColor: "#4a3426",
      gridColor: "#2a2623",
      doneTaskBkgColor: "#34302b",
      doneTaskBorderColor: "#4d4642",
      critBkgColor: "#7f1d1d",
      critBorderColor: "#ef4444",
      todayLineColor: "#ece9e4",
      // State / class diagram fill types
      fillType0: "#2c3a4f",
      fillType1: "#4a3426",
      fillType2: "#3a3d26",
      fillType3: "#43303f",
      fillType4: "#263d44",
      fillType5: "#3d3326",
      fillType6: "#33373d",
      fillType7: "#2a2623",
      // XY chart
      xyChart: {
        backgroundColor: "#1a1715",
        plotColorPalette: cat.slice(0, 6).join(","),
      },
      // Pie chart
      pie1: cat[0],
      pie2: cat[1],
      pie3: cat[2],
      pie4: cat[3],
      pie5: cat[4],
      pie6: cat[5],
      pie7: cat[6],
      pie8: cat[7],
      pieTitleTextColor: "#ece9e4",
      pieSectionTextColor: "#1a1715",
      pieLegendTextColor: "#a89f96",
      pie1TextColor: "#1a1715",
    };
  } else {
    const cat = ["#3b5b8c", "#9a4a23", "#5c6421", "#7a3e6f", "#2f6271", "#6f5130", "#4b5563", "#6b5876"];
    return {
      background: "#ffffff",
      primaryColor: "#f5f5f4",
      primaryTextColor: "#1c1917",
      primaryBorderColor: "#a8a29e",
      lineColor: "#78716c",
      secondaryColor: "#fafaf9",
      tertiaryColor: "#f5f5f4",
      edgeLabelBackground: "#fafaf9",
      nodeBorder: "#a8a29e",
      clusterBkg: "#fafaf9",
      clusterBorder: "#e7e5e4",
      titleColor: "#1c1917",
      // Sequence diagram
      actorBorder: "#a8a29e",
      actorBkg: "#f5f5f4",
      actorTextColor: "#1c1917",
      actorLineColor: "#a8a29e",
      signalColor: "#78716c",
      signalTextColor: "#1c1917",
      labelBoxBkgColor: "#f5f5f4",
      labelBoxBorderColor: "#e7e5e4",
      labelTextColor: "#1c1917",
      loopTextColor: "#1c1917",
      activationBorderColor: "#78716c",
      activationBkgColor: "#e7e5e4",
      sequenceNumberColor: "#ffffff",
      // Gantt
      sectionBkgColor: "#fafaf9",
      altSectionBkgColor: "#ffffff",
      sectionBkgColor2: "#f5f5f4",
      taskBorderColor: cat[0],
      taskBkgColor: "#dbe3ef",
      activeTaskBorderColor: cat[1],
      activeTaskBkgColor: "#f1ddd2",
      gridColor: "#e7e5e4",
      doneTaskBkgColor: "#e7e5e4",
      doneTaskBorderColor: "#a8a29e",
      critBkgColor: "#fee2e2",
      critBorderColor: "#dc2626",
      todayLineColor: "#1c1917",
      // State / class diagram fill types
      fillType0: "#e6ebf3",
      fillType1: "#f3e6df",
      fillType2: "#ecedde",
      fillType3: "#f0e4ee",
      fillType4: "#e1ecef",
      fillType5: "#efe9e1",
      fillType6: "#e9ebee",
      fillType7: "#f5f5f4",
      // XY chart
      xyChart: {
        backgroundColor: "#ffffff",
        plotColorPalette: cat.slice(0, 6).join(","),
      },
      // Pie chart
      pie1: cat[0],
      pie2: cat[1],
      pie3: cat[2],
      pie4: cat[3],
      pie5: cat[4],
      pie6: cat[5],
      pie7: cat[6],
      pie8: cat[7],
      pieTitleTextColor: "#1c1917",
      pieSectionTextColor: "#ffffff",
      pieLegendTextColor: "#78716c",
      pie1TextColor: "#ffffff",
    };
  }
}


// Mermaid is well over a megabyte with its diagram types, and only answers
// that contain a diagram need it — so it is fetched the first time one does.
let mermaidModule: Promise<Mermaid> | null = null;
function loadMermaid(): Promise<Mermaid> {
  mermaidModule ??= import("mermaid").then((m) => m.default);
  return mermaidModule;
}

function initMermaid(mermaid: Mermaid, isDark: boolean) {
  mermaid.initialize({
    startOnLoad: false,
    theme: "base",
    // Diagram source is model output derived from imported PDF text, so it is
    // untrusted input. "strict" encodes HTML in labels and makes `click`
    // directives inert; the rendered SVG is then run through a strict
    // allowlist before it is inserted (see sanitizeMermaidSvg).
    securityLevel: "strict",
    // Must be set at the top level: setting it only under `flowchart` leaves
    // node labels rendering through <foreignObject>, which the SVG allowlist
    // then strips — losing every node label. Verified in a real browser.
    htmlLabels: false,
    fontFamily: "'DM Sans', system-ui, -apple-system, sans-serif",
    fontSize: 12,
    themeVariables: getMermaidThemeVars(isDark) as Record<string, unknown>,
    flowchart: {
      // Repeated per-diagram alongside the top-level setting above, which is
      // the one that actually takes effect.
      htmlLabels: false,
      curve: "basis",
      useMaxWidth: true,
    },
    sequence: {
      diagramMarginX: 12,
      diagramMarginY: 12,
      actorMargin: 40,
      useMaxWidth: true,
    },
    gantt: {
      leftPadding: 60,
      useMaxWidth: true,
    },
  });
}

interface Props {
  code: string;
}

export default function MermaidDiagram({ code }: Props) {
  const id = useId().replace(/:/g, "-");
  const containerRef = useRef<HTMLDivElement>(null);
  const [error, setError] = useState<string | null>(null);
  const [isDark, setIsDark] = useState(
    () => document.documentElement.classList.contains("theme-dark")
  );

  // Observe theme changes on <html>
  useEffect(() => {
    const observer = new MutationObserver(() => {
      setIsDark(document.documentElement.classList.contains("theme-dark"));
    });
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["class"],
    });
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    let cancelled = false;

    async function render() {
      // Declared outside try so the finally block can reference it for cleanup
      const renderId = `mermaid-${id}`;

      try {
        const mermaid = await loadMermaid();
        if (cancelled) return;
        // Re-init mermaid whenever the theme changes, or on first run
        initMermaid(mermaid, isDark);
        const { svg } = await mermaid.render(renderId, sanitizeMermaidCode(code.trim()));
        // sanitizeMermaidCode above repairs syntax only. This is the security
        // boundary: nothing reaches innerHTML that is not on the SVG allowlist.
        const safeSvg = sanitizeMermaidSvg(svg);
        if (!safeSvg) throw new Error("diagram output was not a renderable SVG");
        if (!cancelled && containerRef.current) {
          containerRef.current.innerHTML = safeSvg;
          // Make the SVG responsive without upscaling beyond its natural size
          const svgEl = containerRef.current.querySelector("svg");
          if (svgEl) {
            const naturalWidth = svgEl.viewBox?.baseVal?.width ?? 0;
            svgEl.removeAttribute("height");
            svgEl.style.height = "auto";
            if (naturalWidth > 0) {
              // Cap at natural width so simple diagrams don't stretch to fill the container
              svgEl.style.width = `${naturalWidth}px`;
              svgEl.style.maxWidth = "100%";
            } else {
              svgEl.removeAttribute("width");
              svgEl.style.maxWidth = "100%";
            }
          }
          setError(null);
        }
      } catch (err: unknown) {
        if (!cancelled) {
          const msg = err instanceof Error ? err.message : String(err);
          setError(msg);
        }
      } finally {
        // Mermaid creates a hidden container in document.body (id = "d" + renderId)
        // for rendering.  On failure it is not always removed, leaving raw error
        // text (e.g. "Syntax error in text") visible at the bottom of the page.
        document.getElementById(`d${renderId}`)?.remove();
      }
    }

    render();
    return () => { cancelled = true; };
  }, [code, isDark, id]);

  if (error) {
    return (
      <div className="mermaid-error">
        <span className="mermaid-error__label">⚠ Diagram render error</span>
        <pre className="mermaid-error__code">{code}</pre>
      </div>
    );
  }

  return (
    <div className="mermaid-wrapper">
      <div className="mermaid-wrapper__header">
        <span className="mermaid-wrapper__icon">◈</span>
        <span className="mermaid-wrapper__label">Diagram</span>
      </div>
      <div className="mermaid-diagram" ref={containerRef} />
    </div>
  );
}
