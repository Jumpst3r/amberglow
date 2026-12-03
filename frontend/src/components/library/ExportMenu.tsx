import { useState } from "react";
import { IconDownload } from "./icons";
import { authFetch } from "../../lib/authFetch";
import { type CitationStyleId, type CslItem, renderBibliographyText } from "../../lib/csl";
import { downloadText } from "../../lib/download";
import { DATA_EXPORT_FORMATS, STYLED_EXPORT_FORMATS } from "../../lib/exportFormats";
import OverleafLink from "./OverleafLink";


interface ExportMenuProps {
  /** Endpoint without a query string, e.g. /api/user/collections/__all/bib */
  baseUrl: string;
  /** Label for the menu item that opens the format list. */
  label: string;
  /** Called once a format has been picked, so the parent menu can close. */
  onExported?: () => void;
  /** A collection id or "__all": offers a live Overleaf link for it. Absent
   *  for scopes that cannot have one, such as a collection shared with you. */
  feedScope?: string;
}

// The server names the download after the collection ("library",
// "uncategorized", "Thesis_Related_Work"). A styled list keeps that name.
function baseFileName(res: Response): string {
  const disposition = res.headers.get("Content-Disposition") ?? "";
  const match = /filename="?([^";]+)"?/i.exec(disposition);
  return match ? match[1].replace(/\.[^.]+$/, "") : "bibliography";
}

/**
 * A submenu offering every bibliography format for one collection or library.
 *
 * The data formats are plain download links, so the browser handles the save
 * and the server sets the filename and content type. The styled reference
 * lists are rendered here from the CSL-JSON, off the main thread, and saved
 * once ready; the menu stays open meanwhile to show progress.
 */
export default function ExportMenu({ baseUrl, label, onExported, feedScope }: ExportMenuProps) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<CitationStyleId | null>(null);
  const [failed, setFailed] = useState<CitationStyleId | null>(null);

  const finish = () => {
    setOpen(false);
    onExported?.();
  };

  const exportStyled = async (style: CitationStyleId) => {
    if (busy) return;
    setBusy(style);
    setFailed(null);
    try {
      const res = await authFetch(`${baseUrl}?format=csl`, { credentials: "include" });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const items = (await res.json()) as CslItem[];
      const entries = await renderBibliographyText(items, style);
      downloadText(entries.join("\n") + "\n", `${baseFileName(res)}-${style}.txt`);
      finish();
    } catch (err) {
      console.error("bibliography export failed", err);
      setFailed(style);
    } finally {
      setBusy(null);
    }
  };

  return (
    <div className="lib-export-menu">
      <button
        type="button"
        role="menuitem"
        className="lib-tab-menu__item"
        aria-expanded={open}
        aria-haspopup="menu"
        onClick={() => setOpen((o) => !o)}
      >
        <IconDownload /> {label}
        <svg
          className={`lib-export-menu__chevron${open ? " lib-export-menu__chevron--open" : ""}`}
          width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor"
          strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"
        >
          <polyline points="9 18 15 12 9 6" />
        </svg>
      </button>

      {open && (
        <div className="lib-export-menu__list" role="menu" aria-label={label}>
          {DATA_EXPORT_FORMATS.map((f) => (
            <a
              key={f.id}
              role="menuitem"
              className="lib-export-menu__item"
              href={`${baseUrl}?format=${f.id}`}
              onClick={finish}
            >
              <span className="lib-export-menu__label">{f.label}</span>
              <span className="lib-export-menu__hint">{f.hint}</span>
            </a>
          ))}
          <div className="lib-export-menu__divider" role="separator" />
          {STYLED_EXPORT_FORMATS.map((f) => (
            <button
              key={f.id}
              type="button"
              role="menuitem"
              className="lib-export-menu__item"
              onClick={() => exportStyled(f.id)}
              disabled={busy !== null}
              aria-busy={busy === f.id}
            >
              <span className="lib-export-menu__label">{f.label}</span>
              <span className={`lib-export-menu__hint${failed === f.id ? " lib-export-menu__hint--error" : ""}`}>
                {busy === f.id ? (
                  <>
                    <span className="spinner spinner--sm" /> Formatting…
                  </>
                ) : failed === f.id ? (
                  "Failed. Try again."
                ) : (
                  f.hint
                )}
              </span>
            </button>
          ))}
          {feedScope && (
            <>
              <div className="lib-export-menu__divider" role="separator" />
              <OverleafLink scope={feedScope} />
            </>
          )}
        </div>
      )}
    </div>
  );
}
