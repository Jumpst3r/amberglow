import { useEffect } from "react";
import { TOGGLE_KEY_LABEL } from "../lib/multiSelect";
import { useFocusTrap } from "../hooks/useFocusTrap";

interface Props {
  open: boolean;
  onClose: () => void;
}

interface ShortcutEntry {
  keys: string[];
  label: string;
}

interface ShortcutSection {
  title: string;
  shortcuts: ShortcutEntry[];
}

const SECTIONS: ShortcutSection[] = [
  {
    title: "Global",
    shortcuts: [
      { keys: ["?"], label: "Toggle this help" },
      { keys: ["/"], label: "Focus search bar" },
      { keys: ["Ctrl+B"], label: "Toggle sidebar pin" },
      { keys: ["Esc"], label: "Close panel / modal" },
    ],
  },
  {
    title: "Navigation",
    shortcuts: [
      { keys: ["g", "h"], label: "New chat" },
      { keys: ["g", "l"], label: "Go to Library" },
      { keys: ["g", "u"], label: "Add papers" },
      { keys: ["g", "c"], label: "Go to Discover" },
      { keys: ["g", "w"], label: "Go to Watching" },
    ],
  },
  {
    title: "Library",
    shortcuts: [
      { keys: ["j"], label: "Next document" },
      { keys: ["k"], label: "Previous document" },
      { keys: ["Enter"], label: "Open document detail" },
      { keys: ["Esc"], label: "Close detail pane / clear selection" },
      { keys: ["Esc", "Esc"], label: "Clear search and filters" },
      { keys: ["h"], label: "Move left: detail → paper list → collections → navigation" },
      { keys: ["l"], label: "Move right: collections → paper list → detail / next detail tab" },
      { keys: ["b"], label: "Copy BibTeX" },
      { keys: [`${TOGGLE_KEY_LABEL}+Click`], label: "Add a paper to the selection" },
      { keys: ["Shift+Click"], label: "Select a range of papers" },
      { keys: ["Ctrl+A"], label: "Select every paper on the page" },
    ],
  },
  {
    title: "Collections",
    shortcuts: [
      { keys: ["j", "k", "↑", "↓"], label: "Walk the collection tree" },
      { keys: ["→", "←"], label: "Open / close a collection" },
      { keys: ["Enter"], label: "Show this collection's papers" },
      { keys: ["F2"], label: "Rename the collection" },
      { keys: ["Del"], label: "Delete the collection" },
      { keys: ["Shift+F10"], label: "Open the collection's menu" },
      { keys: ["Right-click"], label: "Open the collection's menu" },
    ],
  },
  {
    title: "Discover",
    shortcuts: [
      { keys: ["j"], label: "Next recommendation" },
      { keys: ["k"], label: "Previous recommendation" },
      { keys: ["Enter"], label: "Open the paper's detail" },
      { keys: ["x"], label: "Hide it from this collection" },
      { keys: ["/"], label: "Search the feed" },
    ],
  },
  {
    title: "Watching",
    shortcuts: [
      { keys: ["j"], label: "Next paper" },
      { keys: ["k"], label: "Previous paper" },
      { keys: ["Enter"], label: "Open the paper's detail" },
      { keys: ["x"], label: "Not interested" },
      { keys: ["Shift+F10"], label: "Actions for the row" },
      { keys: ["/"], label: "Search the papers" },
    ],
  },
  {
    title: "PDF annotations",
    shortcuts: [
      { keys: ["Ctrl+H"], label: "Annotate selection in last-used color and style" },
      { keys: ["1–6"], label: "Mark the selection in that color" },
      { keys: ["h", "u", "s", "b"], label: "Highlight, underline, strikethrough, box" },
      { keys: ["Enter"], label: "Mark it in the current color" },
      { keys: ["n"], label: "Write a note on it" },
      { keys: ["c"], label: "Copy the quote with its citation" },
      { keys: ["Esc"], label: "Dismiss the toolbar or the annotation card" },
      { keys: ["Backspace"], label: "Delete the open annotation (undoable)" },
      { keys: ["j"], label: "Jump to next annotation" },
      { keys: ["k"], label: "Jump to previous annotation" },
      { keys: ["Ctrl+F"], label: "Search inside the document" },
    ],
  },
];

export default function KeyboardShortcutsHelp({ open, onClose }: Props) {
  const dialogRef = useFocusTrap<HTMLDivElement>(open);

  useEffect(() => {
    if (!open) return;
    const handler = (e: KeyboardEvent) => {
      if (e.key === "Escape") { e.preventDefault(); onClose(); }
    };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [open, onClose]);

  if (!open) return null;

  return (
    <div className="kbd-help-backdrop" onClick={onClose}>
      <div
        className="kbd-help-dialog"
        ref={dialogRef}
        tabIndex={-1}
        role="dialog"
        aria-label="Keyboard shortcuts"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="kbd-help-header">
          <h2 className="kbd-help-title">Keyboard shortcuts</h2>
          <button className="kbd-help-close" onClick={onClose} aria-label="Close">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" />
            </svg>
          </button>
        </div>
        <div className="kbd-help-body">
          {SECTIONS.map((section) => (
            <div key={section.title} className="kbd-help-section">
              <h3 className="kbd-help-section-title">{section.title}</h3>
              <ul className="kbd-help-list">
                {section.shortcuts.map((s, i) => (
                  <li key={i} className="kbd-help-row">
                    <span className="kbd-help-keys">
                      {s.keys.map((k, ki) => (
                        <span key={ki}>
                          {ki > 0 && <span className="kbd-help-then">then</span>}
                          <kbd className="kbd-key">{k}</kbd>
                        </span>
                      ))}
                    </span>
                    <span className="kbd-help-label">{s.label}</span>
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </div>
        <div className="kbd-help-footer">
          Press <kbd className="kbd-key">Esc</kbd> or <kbd className="kbd-key">?</kbd> to dismiss
        </div>
      </div>
    </div>
  );
}
