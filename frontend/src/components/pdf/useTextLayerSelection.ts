import { useEffect } from "react";

/**
 * Keep drag-selection on a PDF text layer word-accurate.
 *
 * The text layer is a stack of absolutely positioned runs with empty space
 * between them. In Chromium and WebKit, dragging across that space hit-tests
 * the layer itself, and the selection leaps to cover everything from the
 * anchor to the end of the page — the reader drags to a word and a whole
 * block lights up. pdf.js's own viewer avoids this by moving the layer's
 * `.endOfContent` sentinel next to the run being extended, so the gap resolves
 * to that run instead of the end of the page. react-pdf ships the sentinel
 * and its CSS but not the listener that moves it; this is that listener.
 */
export function useTextLayerSelection(enabled = true) {
  useEffect(() => {
    if (!enabled) return;
    // Firefox resolves the gaps correctly on its own.
    if (typeof CSS !== "undefined" && CSS.supports?.("-moz-user-select", "none")) return;

    let pointerDown = false;
    let prevRange: Range | null = null;
    const moved = new Set<HTMLElement>();

    const layerOf = (node: Node | null) =>
      (node instanceof Element ? node : node?.parentElement)?.closest<HTMLElement>(".textLayer") ?? null;

    const reset = (layer: HTMLElement) => {
      const end = layer.querySelector<HTMLElement>(".endOfContent");
      if (end && end.parentElement !== layer) layer.append(end);
      if (end) { end.style.width = ""; end.style.height = ""; }
      layer.classList.remove("selecting");
      moved.delete(layer);
    };
    const resetAll = () => {
      for (const layer of [...moved]) reset(layer);
      document.querySelectorAll<HTMLElement>(".textLayer.selecting").forEach(reset);
      prevRange = null;
    };

    const onPointerDown = () => { pointerDown = true; };
    const onPointerUp = () => { pointerDown = false; resetAll(); };
    const onKeyUp = () => { if (!pointerDown) resetAll(); };

    const onSelectionChange = () => {
      if (!pointerDown) return;
      const selection = document.getSelection();
      if (!selection || selection.rangeCount === 0 || selection.isCollapsed) return;
      const range = selection.getRangeAt(0);

      // Which end is moving: if the end matches last time, the reader is dragging the start.
      const modifyStart = !!prevRange && (
        range.compareBoundaryPoints(Range.END_TO_END, prevRange) === 0 ||
        range.compareBoundaryPoints(Range.START_TO_END, prevRange) === 0
      );
      let anchor: Node | null = modifyStart ? range.startContainer : range.endContainer;
      if (anchor?.nodeType === Node.TEXT_NODE) anchor = anchor.parentNode;
      // A selection ending at offset 0 of a node really ends at the previous run.
      if (!modifyStart && range.endOffset === 0 && anchor) {
        do {
          while (anchor && !anchor.previousSibling) anchor = anchor.parentNode;
          anchor = anchor?.previousSibling ?? null;
        } while (anchor && !anchor.childNodes.length);
      }
      prevRange = range.cloneRange();

      const layer = layerOf(anchor);
      if (!layer || !anchor) return;
      // Climb out of our highlight <mark>s to the text run itself: the sentinel is a
      // sibling of runs, never inserted inside one.
      let run = anchor as Element;
      while (run.parentElement && run.parentElement !== layer && !run.parentElement.classList.contains("markedContent")) {
        run = run.parentElement;
      }
      if (run === layer || !run.parentElement) return;
      const end = layer.querySelector<HTMLElement>(".endOfContent");
      if (!end || end === run) return;
      layer.classList.add("selecting");
      end.style.width = layer.style.width;
      end.style.height = layer.style.height;
      run.parentElement.insertBefore(end, modifyStart ? run : run.nextSibling);
      moved.add(layer);
    };

    document.addEventListener("pointerdown", onPointerDown, true);
    document.addEventListener("pointerup", onPointerUp, true);
    document.addEventListener("keyup", onKeyUp);
    window.addEventListener("blur", onPointerUp);
    document.addEventListener("selectionchange", onSelectionChange);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown, true);
      document.removeEventListener("pointerup", onPointerUp, true);
      document.removeEventListener("keyup", onKeyUp);
      window.removeEventListener("blur", onPointerUp);
      document.removeEventListener("selectionchange", onSelectionChange);
      resetAll();
    };
  }, [enabled]);
}
