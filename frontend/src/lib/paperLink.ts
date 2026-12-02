/**
 * Reads a paper reference out of whatever a reader pasted or shared.
 *
 * A phone's share sheet hands over a page title, a sentence and a URL in any
 * mix — "Check this out https://arxiv.org/abs/1706.03762" is typical — and a
 * reader typing by hand pastes a DOI as often as a link. This finds the first
 * usable reference in the text and says which kind it is.
 *
 * arXiv abstract pages are turned into their PDF address, since the importer
 * fetches the PDF itself; doi.org links are treated as the DOI they carry.
 */

export type PaperLink =
  | { kind: "doi"; doi: string }
  | { kind: "url"; url: string };

const DOI_RE = /\b(10\.\d{4,9}\/[^\s"'<>]+)/i;
const URL_RE = /\bhttps?:\/\/[^\s"'<>]+/i;

/** Trailing punctuation a sentence leaves stuck to a link. */
function trimTrailing(s: string): string {
  return s.replace(/[).,;:!?\]]+$/, "");
}

function arxivPdf(url: URL): string | null {
  if (!/(^|\.)arxiv\.org$/i.test(url.hostname)) return null;
  const m = url.pathname.match(/^\/(?:abs|pdf)\/(.+?)(?:\.pdf)?\/?$/i);
  if (!m) return null;
  return `https://arxiv.org/pdf/${m[1]}`;
}

export function parsePaperLink(input: string): PaperLink | null {
  const text = input.trim();
  if (!text) return null;

  const urlMatch = text.match(URL_RE);
  if (urlMatch) {
    const raw = trimTrailing(urlMatch[0]);
    let url: URL;
    try {
      url = new URL(raw);
    } catch {
      return null;
    }
    if (/(^|\.)doi\.org$/i.test(url.hostname)) {
      const doi = decodeURIComponent(url.pathname.replace(/^\//, ""));
      return DOI_RE.test(doi) ? { kind: "doi", doi: trimTrailing(doi) } : null;
    }
    const pdf = arxivPdf(url);
    if (pdf) return { kind: "url", url: pdf };
    // A publisher's page whose address carries the DOI (dl.acm.org/doi/…,
    // link.springer.com/article/…) is the paper, not a web page about it.
    if (!isPaperHostUrl(url.toString())) {
      const doiInPath = decodeURIComponent(url.pathname).match(DOI_RE);
      if (doiInPath) return { kind: "doi", doi: trimTrailing(doiInPath[1]).replace(/\.pdf$/i, "") };
    }
    return { kind: "url", url: url.toString() };
  }

  const doiMatch = text.match(DOI_RE);
  if (doiMatch) return { kind: "doi", doi: trimTrailing(doiMatch[1]) };

  // A bare arXiv id ("2401.01234" or "arXiv:2401.01234v2").
  const arxivId = text.match(/^(?:arxiv:)?(\d{4}\.\d{4,5}(?:v\d+)?)$/i);
  if (arxivId) return { kind: "url", url: `https://arxiv.org/pdf/${arxivId[1]}` };

  return null;
}

/** The hosts the server imports a paper's PDF from by its link (the
 *  backend's oafetch.importHosts). Any other address is a web page. */
const PAPER_HOSTS = /^(?:(?:www\.|export\.)?arxiv|(?:www\.)?(?:biorxiv|medrxiv))\.org$/i;

/** Whether a link is one the importer fetches a paper from, rather than a
 *  web page to keep as one. */
export function isPaperHostUrl(url: string): boolean {
  try {
    return PAPER_HOSTS.test(new URL(url).hostname);
  } catch {
    return false;
  }
}

/**
 * The link to hand out when a reader shares a paper: the paper's DOI where it
 * has one, which anyone can open, and the app's own page for it only as a
 * fallback. A stored DOI may arrive as a bare DOI, `doi:…` or a doi.org URL.
 */
export function paperShareUrl(doc: { id: string; doi?: string | null }, origin = window.location.origin): string {
  const doi = (doc.doi ?? "").trim().match(DOI_RE)?.[1];
  if (doi) return `https://doi.org/${trimTrailing(doi)}`;
  return `${origin}/library/doc/${encodeURIComponent(doc.id)}`;
}
