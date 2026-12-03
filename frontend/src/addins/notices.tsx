import { retractionFact, retractionTitle } from "../lib/retraction";
import type { PaperNotice } from "./api";
import type { DocHost } from "./host";
import { PaneLink } from "./ui";
import { appUrl } from "./ui-helpers";

// Retractions and published versions, as the pane shows them. The library's
// background passes find both; the pane warns, it never stops anyone citing:
// a retracted paper is sometimes cited precisely because it was retracted.

export type Notices = Record<string, PaperNotice>;

/** "Published: ICML 2024", or "Published" when DBLP gave no venue. */
function publishedLabel(n: NonNullable<PaperNotice["published_version"]>): string {
  const where = [n.venue, n.year].filter(Boolean).join(" ");
  return where ? `Published: ${where}` : "Published version available";
}

/** The tags under a paper in the results. */
export function NoticeTags({ notice }: { notice: PaperNotice | undefined }) {
  if (!notice) return null;
  return (
    <>
      {notice.retraction && (
        <span className="tag tag--danger" title={retractionTitle(notice.retraction)}>
          {retractionFact(notice.retraction)}
        </span>
      )}
      {notice.published_version && (
        <span className="tag tag--info" title="This preprint has since been published. Open it in your library to cite the published version.">
          {publishedLabel(notice.published_version)}
        </span>
      )}
    </>
  );
}

/**
 * Under the bar: what to know about the papers about to be cited, each with
 * a way to act on it (the notice; the paper in the library, where the
 * preprint can be switched to its published version).
 */
export function NoticeWarnings({ host, papers, notices }: { host: DocHost; papers: { id: string; short: string }[]; notices: Notices }) {
  const flagged = papers.filter((p) => notices[p.id]);
  if (!flagged.length) return null;
  return (
    <ul className="cv__warnings" aria-label="Notices about these papers">
      {flagged.map((p) => {
        const n = notices[p.id];
        const r = n.retraction;
        const v = n.published_version;
        return (
          <li key={p.id} className={`cv__warning${r ? " cv__warning--danger" : ""}`}>
            {r ? (
              <span>
                <strong>{p.short}</strong>: {retractionFact(r).toLowerCase()}.{" "}
                {r.notice_doi && <PaneLink host={host} href={`https://doi.org/${r.notice_doi}`}>Read the notice</PaneLink>}
              </span>
            ) : (
              v && (
                <span>
                  <strong>{p.short}</strong> is a preprint
                  {[v.venue, v.year].some(Boolean) ? `, since published in ${[v.venue, v.year].filter(Boolean).join(" ")}` : " with a published version"}.{" "}
                  <PaneLink host={host} href={appUrl(`/library/doc/${encodeURIComponent(p.id)}`)}>Switch in library</PaneLink>
                </span>
              )
            )}
          </li>
        );
      })}
    </ul>
  );
}
