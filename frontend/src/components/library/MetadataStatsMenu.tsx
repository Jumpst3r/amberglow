import { useEffect, useMemo, useRef, useState } from "react";
import type { UserDocument } from "../../types/library";
import { IconStats } from "./icons";
import { METADATA_FIELDS } from "../../lib/metadataCompleteness";

interface MetadataStatsMenuProps {
  documents: UserDocument[];
  filterMissingMetadata?: boolean;
  setFilterMissingMetadata?: (v: boolean) => void;
}

type FieldStat = { key: string; label: string; missing: number };

export default function MetadataStatsMenu({ documents, filterMissingMetadata = false, setFilterMissingMetadata }: MetadataStatsMenuProps) {
  const [open, setOpen] = useState(false);
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const onClick = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setOpen(false);
        triggerRef.current?.focus();
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
        triggerRef.current?.focus();
      }
    };
    document.addEventListener("click", onClick);
    document.addEventListener("keydown", onKey);
    return () => { document.removeEventListener("click", onClick); document.removeEventListener("keydown", onKey); };
  }, [open]);

  const { papers, stats, incompletePapers } = useMemo(() => {
    const papers = documents.filter((d) => d.is_research_paper);
    const fields: FieldStat[] = METADATA_FIELDS.map((f) => ({ key: f.key, label: f.label, missing: 0 }));
    let incompletePapers = 0;
    for (const d of papers) {
      let any = false;
      METADATA_FIELDS.forEach((f, i) => {
        if (f.missing(d)) { fields[i].missing += 1; any = true; }
      });
      if (any) incompletePapers += 1;
    }
    return { papers, stats: fields, incompletePapers };
  }, [documents]);

  const total = papers.length;
  const completeRate = total === 0 ? 100 : Math.round(((total - incompletePapers) / total) * 100);

  return (
    <div className="lib-metastats" ref={wrapRef}>
      {/* Same pill as the other facets in the bar: it filters (show only
          incomplete papers) as well as reports, so it should not read as a
          stray icon parked next to them. */}
      <button
        ref={triggerRef}
        type="button"
        className={`lib-facet__trigger${filterMissingMetadata ? " lib-facet__trigger--active" : ""}${open ? " lib-facet__trigger--open" : ""}`}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={incompletePapers > 0 ? `Metadata completeness: ${incompletePapers} papers need details` : "Metadata completeness"}
        title={incompletePapers > 0 ? `${incompletePapers} papers need metadata` : "Metadata completeness"}
        onClick={() => setOpen((v) => !v)}
      >
        <span className="lib-facet__icon"><IconStats /></span>
        <span className="lib-facet__label">Metadata</span>
        {filterMissingMetadata ? (
          <>
            <span className="lib-facet__sep" aria-hidden="true" />
            <span className="lib-facet__value">Incomplete</span>
          </>
        ) : incompletePapers > 0 && (
          <span className="lib-facet__badge">{incompletePapers}</span>
        )}
        <svg className="lib-facet__chevron" width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <polyline points="6 9 12 15 18 9" />
        </svg>
      </button>

      {open && (
        <div className="lib-metastats__menu" role="dialog" aria-label="Metadata completeness">
          <div className="lib-metastats__head">
            <strong className="lib-metastats__title">Metadata completeness</strong>
            <span className="lib-metastats__sub">
              {total === 0
                ? "No research papers yet"
                : `${total - incompletePapers} of ${total} papers complete · ${completeRate}%`}
            </span>
          </div>

          {total > 0 && (
            <ul className="lib-metastats__list">
              {stats.map((s) => {
                const pct = total === 0 ? 0 : Math.round((s.missing / total) * 100);
                return (
                  <li key={s.key} className="lib-metastats__row">
                    <span className="lib-metastats__row-label">{s.label}</span>
                    <span className="lib-metastats__row-bar" aria-hidden="true">
                      <span className="lib-metastats__row-bar-fill" style={{ width: `${pct}%` }} />
                    </span>
                    <span className={`lib-metastats__row-count${s.missing > 0 ? " lib-metastats__row-count--warn" : ""}`}>
                      {s.missing === 0 ? "—" : `${s.missing} missing`}
                    </span>
                  </li>
                );
              })}
            </ul>
          )}

          {setFilterMissingMetadata && incompletePapers > 0 && (
            <button
              type="button"
              className={`lib-metastats__filter-btn${filterMissingMetadata ? " lib-metastats__filter-btn--active" : ""}`}
              onClick={() => { setFilterMissingMetadata(!filterMissingMetadata); setOpen(false); }}
            >
              {filterMissingMetadata
                ? `Showing ${incompletePapers} incomplete · clear filter`
                : `Show only incomplete papers (${incompletePapers})`}
            </button>
          )}

          <p className="lib-metastats__foot">
            Counts research papers only. Non-paper uploads are excluded.
          </p>
        </div>
      )}
    </div>
  );
}
