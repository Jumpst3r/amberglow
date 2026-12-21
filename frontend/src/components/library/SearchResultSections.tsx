import { useMemo, useState } from "react";
import type { AnnotationHit } from "../../hooks/useDeepSearch";
import { useAuthorIdentities, identityKey } from "../../hooks/useAuthorIdentities";
import type { AuthorIdentity, IdentityState } from "../../hooks/useAuthorIdentities";
import { useFollowedAuthors } from "../../hooks/useFollowedAuthors";
import { HIGHLIGHT_COLORS } from "../../lib/highlights";
import { shortAuthors } from "../../lib/authors";
import { normalizeText } from "../../lib/fuzzy";
import { snippetRuns } from "../../lib/searchAuthors";
import type { AuthorMatch } from "../../lib/searchAuthors";
import { IconCheck, IconPlus } from "./icons";

// ── The rest of a library search ───────────────────────────────
//
// The papers a query finds are the library list itself. Under them come the
// other kinds of match: authors whose names match (as cards), notes and
// highlights (gathered under the paper they were marked in), and the passage
// of each abstract that is the only reason its paper is in the list.

/** Rows shown before a section asks to be expanded. */
const AUTHORS_SHOWN = 6;
const ANNOTATIONS_SHOWN = 6;
const ABSTRACTS_SHOWN = 6;

/** A paper the query found in its abstract, with the passage it landed in. */
export interface AbstractMatch {
  docId: string;
  title: string;
  /** Authors and year, as the notes' cards show them. */
  byline: string;
  /** The passage, with [[hl]]…[[/hl]] around the matched terms. */
  snippet: string;
}

interface Props {
  /** What was searched for: the part of each name it matched is set off. */
  query?: string;
  authors: AuthorMatch[];
  /** Matching notes and highlights. The search bar's spinner says when the
   *  server is still looking, so the section simply appears when they do. */
  annotations: AnnotationHit[];
  /** Papers found by their abstract alone, best first. */
  abstracts?: AbstractMatch[];
  onOpenAuthor: (name: string, doi?: string) => void;
  /** Show the library's papers by this author (narrows the search to them). */
  onFilterByAuthor: (name: string) => void;
  onOpenAnnotation: (hit: AnnotationHit) => void;
  onOpenPaper: (docId: string) => void;
}

export default function SearchResultSections({
  query = "", authors, annotations, abstracts = [],
  onOpenAuthor, onFilterByAuthor, onOpenAnnotation, onOpenPaper,
}: Props) {
  if (authors.length === 0 && annotations.length === 0 && abstracts.length === 0) return null;
  return (
    <div className="lib-xsearch">
      {authors.length > 0 && (
        <AuthorsSection query={query} authors={authors} onOpenAuthor={onOpenAuthor} onFilterByAuthor={onFilterByAuthor} />
      )}
      {annotations.length > 0 && (
        <AnnotationsSection
          annotations={annotations}
          onOpenAnnotation={onOpenAnnotation}
          onOpenPaper={onOpenPaper}
        />
      )}
      {abstracts.length > 0 && (
        <AbstractsSection abstracts={abstracts} onOpenPaper={onOpenPaper} />
      )}
    </div>
  );
}

function SectionRule({ id, title, count, expanded, total, shown, onToggle }: {
  id: string; title: string; count?: number;
  expanded: boolean; total: number; shown: number; onToggle: () => void;
}) {
  return (
    <div className="lib-xsearch__rule" id={id}>
      <span className="lib-xsearch__rule-title">{title}</span>
      {count !== undefined && <span className="lib-xsearch__rule-count">{count}</span>}
      <span className="lib-xsearch__rule-line" aria-hidden="true" />
      {total > shown && (
        <button type="button" className="lib-xsearch__rule-more" onClick={onToggle} aria-expanded={expanded}>
          {expanded ? "Show fewer" : `Show all ${total}`}
        </button>
      )}
    </div>
  );
}

// ── Authors ────────────────────────────────────────────────────

function AuthorsSection({ query, authors, onOpenAuthor, onFilterByAuthor }: {
  query: string;
  authors: AuthorMatch[];
  onOpenAuthor: Props["onOpenAuthor"];
  onFilterByAuthor: Props["onFilterByAuthor"];
}) {
  const [expanded, setExpanded] = useState(false);
  const shown = expanded ? authors : authors.slice(0, AUTHORS_SHOWN);
  const queries = useMemo(() => shown.map((a) => ({ name: a.name, doi: a.doi })), [shown]);
  const identities = useAuthorIdentities(queries);
  const followed = useFollowedAuthors();

  return (
    <section className="lib-xsearch__section" aria-label="Authors matching the search">
      <SectionRule
        id="lib-xsearch-authors"
        title="Authors"
        count={authors.length}
        expanded={expanded}
        total={authors.length}
        shown={AUTHORS_SHOWN}
        onToggle={() => setExpanded((v) => !v)}
      />
      <div className="lib-xsearch__people" role="list">
        {shown.map((a) => (
          <AuthorCard
            key={a.key}
            query={query}
            author={a}
            identity={identities.get(identityKey({ name: a.name, doi: a.doi })) ?? null}
            followed={followed}
            onOpen={() => onOpenAuthor(a.name, a.doi)}
            onFilter={() => onFilterByAuthor(a.name)}
          />
        ))}
      </div>
    </section>
  );
}

/** First and last initial: "Jane Q. Doe" is JD, "Madonna" is M. */
function initials(name: string): string {
  const words = name.split(/[\s.]+/).filter(Boolean);
  if (words.length === 0) return "?";
  const first = [...words[0]][0] ?? "";
  const last = words.length > 1 ? [...words[words.length - 1]][0] ?? "" : "";
  return (first + last).toUpperCase();
}

/** The name with the beginnings the query matched set off, word by word. */
function MatchedName({ name, query }: { name: string; query: string }) {
  const terms = normalizeText(query).split(" ").filter(Boolean).sort((a, b) => b.length - a.length);
  return (
    <>
      {name.split(/(\s+)/).map((word, i) => {
        // Only where the typed letters map one-to-one onto the printed ones;
        // a name that normalises to a different length is left plain.
        const term = terms.find((t) => normalizeText(word.slice(0, t.length)) === t);
        return term
          ? <span key={i}><mark>{word.slice(0, term.length)}</mark>{word.slice(term.length)}</span>
          : <span key={i}>{word}</span>;
      })}
    </>
  );
}

function AuthorCard({ query, author, identity, followed, onOpen, onFilter }: {
  query: string;
  author: AuthorMatch;
  identity: IdentityState;
  followed: ReturnType<typeof useFollowedAuthors>;
  onOpen: () => void;
  onFilter: () => void;
}) {
  const known: AuthorIdentity | null = identity && identity !== "pending" ? identity : null;
  // A followed author is recognised by profile once that is known, and by
  // name before then, so the card does not offer to follow someone twice.
  const follow = followed.authors.find((f) =>
    known ? f.author_id === known.id : normalizeText(f.name) === author.key);
  const affiliation = known?.affiliation || follow?.affiliation || "";
  const years = author.firstYear
    ? author.firstYear === author.lastYear ? `${author.firstYear}` : `${author.firstYear}–${author.lastYear}`
    : "";
  const n = author.docIds.length;

  return (
    <div className={`lib-xsearch__person${follow ? " lib-xsearch__person--followed" : ""}`} role="listitem">
      <span className="lib-xsearch__avatar" aria-hidden="true">{initials(author.name)}</span>
      <div className="lib-xsearch__person-body">
        <div className="lib-xsearch__person-head">
          {/* The card's own target, stretched over the whole card; the other
              controls sit above it. */}
          <button type="button" className="lib-xsearch__person-name" onClick={onOpen} title={`See ${author.name}'s work`}>
            <MatchedName name={author.name} query={query} />
          </button>
          {known?.orcid && (
            <a
              className="lib-xsearch__orcid"
              href={`https://orcid.org/${known.orcid}`}
              target="_blank"
              rel="noopener noreferrer"
              title={`ORCID ${known.orcid}`}
              aria-label={`${author.name} on ORCID (${known.orcid})`}
            >
              <IconOrcid />
            </a>
          )}
        </div>
        <span className="lib-xsearch__person-affil" title={affiliation || undefined}>
          {identity === "pending" && !affiliation
            ? <span className="lib-xsearch__placeholder" aria-label="Looking up affiliation" />
            : affiliation || <span className="lib-xsearch__person-unknown">No affiliation on record</span>}
        </span>
        <div className="lib-xsearch__person-foot">
          <button type="button" className="lib-xsearch__person-papers" onClick={onFilter}
            title={`Show only your papers by ${author.name}`}>
            <strong>{n}</strong> {n === 1 ? "paper" : "papers"} here
          </button>
          {years && <span className="lib-xsearch__person-years">{years}</span>}
        </div>
      </div>
      <FollowAction name={author.name} identity={identity} following={follow} followed={followed} />
    </div>
  );
}

function FollowAction({ name, identity, following, followed }: {
  name: string;
  identity: IdentityState;
  following: { author_id: string } | undefined;
  followed: ReturnType<typeof useFollowedAuthors>;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const known = identity && identity !== "pending" ? identity : null;
  const canAct = !!following || !!known;

  const toggle = async () => {
    if (busy || !canAct) return;
    setBusy(true);
    setError("");
    try {
      if (following) await followed.unfollow(following.author_id);
      else if (known) await followed.follow({ author_id: known.id, name: known.name || name, affiliation: known.affiliation });
    } catch (e) {
      setError(e instanceof Error ? e.message : "Couldn't update the follow.");
    } finally {
      setBusy(false);
    }
  };

  const title = error
    ? error
    : following ? `Stop following ${name}`
    : known ? `Follow ${name}`
    : identity === "pending" ? "Looking up who this is…"
    : "Can't identify this author (no DOIs to match)";

  return (
    <button
      type="button"
      className={`lib-xsearch__action lib-xsearch__follow${following ? " lib-xsearch__action--on" : ""}${error ? " lib-xsearch__action--error" : ""}`}
      onClick={toggle}
      disabled={!canAct || busy}
      aria-pressed={!!following}
      title={title}
    >
      {following ? <IconCheck /> : <IconPlus />}
      <span>{following ? "Following" : "Follow"}</span>
    </button>
  );
}

/** The ORCID iD mark: a lowercase "iD" in a disc. */
function IconOrcid() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" aria-hidden="true">
      <circle cx="12" cy="12" r="12" fill="currentColor" />
      <g fill="var(--surface)">
        <circle cx="7.6" cy="6.9" r="1.15" />
        <rect x="6.7" y="9.2" width="1.8" height="8.4" />
        <path d="M10.6 9.2h3.5c3.1 0 4.7 2 4.7 4.2 0 2.4-1.9 4.2-4.7 4.2h-3.5V9.2zm1.8 1.6v5.2h1.5c2.2 0 3-1.4 3-2.6 0-1.6-1-2.6-3-2.6h-1.5z" />
      </g>
    </svg>
  );
}

function IconNote() {
  return (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9z" />
      <polyline points="14 3 14 9 20 9" />
      <line x1="8" y1="13" x2="16" y2="13" /><line x1="8" y1="17" x2="13" y2="17" />
    </svg>
  );
}

function IconCopy() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect x="9" y="9" width="12" height="12" rx="2" />
      <path d="M5 15V5a2 2 0 0 1 2-2h10" />
    </svg>
  );
}

// ── Notes and highlights ───────────────────────────────────────

interface PaperGroup {
  docId: string;
  title: string;
  byline: string;
  hits: AnnotationHit[];
}

/** The hits gathered under their papers, each paper where its best hit
 *  ranked: one paper said twice is one card, not two rows repeating it. */
function groupByPaper(hits: readonly AnnotationHit[]): PaperGroup[] {
  const groups = new Map<string, PaperGroup>();
  for (const h of hits) {
    let g = groups.get(h.document_id);
    if (!g) {
      g = {
        docId: h.document_id,
        title: h.document_title,
        byline: [shortAuthors(h.authors), h.pub_year].filter(Boolean).join(" · "),
        hits: [],
      };
      groups.set(h.document_id, g);
    }
    g.hits.push(h);
  }
  return [...groups.values()];
}

function AnnotationsSection({ annotations, onOpenAnnotation, onOpenPaper }: {
  annotations: AnnotationHit[];
  onOpenAnnotation: Props["onOpenAnnotation"];
  onOpenPaper: Props["onOpenPaper"];
}) {
  const [expanded, setExpanded] = useState(false);
  const groups = useMemo(
    () => groupByPaper(expanded ? annotations : annotations.slice(0, ANNOTATIONS_SHOWN)),
    [annotations, expanded],
  );
  return (
    <section className="lib-xsearch__section" aria-label="Notes and highlights matching the search">
      <SectionRule
        id="lib-xsearch-notes"
        title="Notes & highlights"
        count={annotations.length}
        expanded={expanded}
        total={annotations.length}
        shown={ANNOTATIONS_SHOWN}
        onToggle={() => setExpanded((v) => !v)}
      />
      <div className="lib-xsearch__papers" role="list">
        {groups.map((g) => (
          <div key={g.docId} className="lib-xsearch__paper" role="listitem">
            <button type="button" className="lib-xsearch__paper-head" onClick={() => onOpenPaper(g.docId)} title={`Open “${g.title}”`}>
              <span className="lib-xsearch__paper-title">{g.title}</span>
              {g.byline && <span className="lib-xsearch__paper-byline">{g.byline}</span>}
            </button>
            <ul className="lib-xsearch__hits">
              {g.hits.map((h) => (
                <AnnotationRow key={`${h.kind}:${h.id}`} hit={h} onOpen={() => onOpenAnnotation(h)} />
              ))}
            </ul>
          </div>
        ))}
      </div>
    </section>
  );
}

function Snippet({ text }: { text: string }) {
  return (
    <>
      {snippetRuns(text).map((r, i) => (r.mark ? <mark key={i}>{r.text}</mark> : <span key={i}>{r.text}</span>))}
    </>
  );
}

const plain = (snippet: string) => snippetRuns(snippet).map((r) => r.text).join("");

function AnnotationRow({ hit, onOpen }: { hit: AnnotationHit; onOpen: () => void }) {
  const [copied, setCopied] = useState(false);
  const isHighlight = hit.kind === "highlight";
  const color = HIGHLIGHT_COLORS.find((c) => c.id === hit.color) ?? HIGHLIGHT_COLORS[0];
  const where = isHighlight ? (hit.page > 0 ? `p. ${hit.page}` : "Highlight") : "Note";

  const copy = async () => {
    const quote = isHighlight ? `“${plain(hit.snippet)}”` : plain(hit.snippet);
    try {
      await navigator.clipboard.writeText(`${quote}\n— ${hit.document_title}${isHighlight && hit.page > 0 ? `, p. ${hit.page}` : ""}`);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1400);
    } catch { /* clipboard refused: nothing to undo */ }
  };

  return (
    <li className={`lib-xsearch__hit lib-xsearch__hit--${hit.kind}`}>
      <button
        type="button"
        className="lib-xsearch__hit-main"
        onClick={onOpen}
        title={isHighlight ? (hit.page > 0 ? `Open the paper at p. ${hit.page}` : "Open the paper") : "Open the paper's notes"}
      >
        {/* Where it is, and what kind of thing: a highlight wears the colour
            the reader marked it in, a note the page it was written on. */}
        <span className="lib-xsearch__where" aria-label={isHighlight ? `${color.label} highlight, ${where}` : "Note"}>
          {isHighlight
            ? <span className="lib-xsearch__swatch" style={{ background: color.accent }} aria-hidden="true" />
            : <IconNote />}
          <span>{where}</span>
        </span>
        <span className="lib-xsearch__hit-text">
          <span className="lib-xsearch__quote">
            {isHighlight
              ? <span className="lib-xsearch__marker" style={{ backgroundColor: color.rgba }}><Snippet text={hit.snippet} /></span>
              : <Snippet text={hit.snippet} />}
          </span>
          {hit.comment && (
            <span className="lib-xsearch__comment"><Snippet text={hit.comment} /></span>
          )}
        </span>
      </button>
      <button
        type="button"
        className={`lib-xsearch__copy${copied ? " lib-xsearch__copy--done" : ""}`}
        onClick={copy}
        title="Copy with its source"
        aria-label={copied ? "Copied" : "Copy with its source"}
      >
        {copied ? <IconCheck /> : <IconCopy />}
      </button>
    </li>
  );
}

// ── Abstracts ──────────────────────────────────────────────────

/** The papers the query found only in their abstract, each with the passage:
 *  the list's "abstract" badge says where, this says what. */
function AbstractsSection({ abstracts, onOpenPaper }: {
  abstracts: AbstractMatch[];
  onOpenPaper: Props["onOpenPaper"];
}) {
  const [expanded, setExpanded] = useState(false);
  const shown = expanded ? abstracts : abstracts.slice(0, ABSTRACTS_SHOWN);
  return (
    <section className="lib-xsearch__section" aria-label="Abstracts matching the search">
      <SectionRule
        id="lib-xsearch-abstracts"
        title="In abstracts"
        count={abstracts.length}
        expanded={expanded}
        total={abstracts.length}
        shown={ABSTRACTS_SHOWN}
        onToggle={() => setExpanded((v) => !v)}
      />
      <div className="lib-xsearch__papers" role="list">
        {shown.map((a) => (
          <div key={a.docId} className="lib-xsearch__paper" role="listitem">
            <button type="button" className="lib-xsearch__paper-head" onClick={() => onOpenPaper(a.docId)} title={`Open “${a.title}”`}>
              <span className="lib-xsearch__paper-title">{a.title}</span>
              {a.byline && <span className="lib-xsearch__paper-byline">{a.byline}</span>}
            </button>
            <ul className="lib-xsearch__hits">
              <AbstractRow match={a} onOpen={() => onOpenPaper(a.docId)} />
            </ul>
          </div>
        ))}
      </div>
    </section>
  );
}

function AbstractRow({ match, onOpen }: { match: AbstractMatch; onOpen: () => void }) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(`“${plain(match.snippet)}”\n— ${match.title}`);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1400);
    } catch { /* clipboard refused: nothing to undo */ }
  };
  return (
    <li className="lib-xsearch__hit lib-xsearch__hit--abstract">
      {/* No "where" label: the section already says these are abstracts, so
          the passage takes the row's whole width. */}
      <button type="button" className="lib-xsearch__hit-main lib-xsearch__hit-main--bare" onClick={onOpen} title="Open the paper">
        <span className="lib-xsearch__hit-text">
          <span className="lib-xsearch__quote"><Snippet text={match.snippet} /></span>
        </span>
      </button>
      <button
        type="button"
        className={`lib-xsearch__copy${copied ? " lib-xsearch__copy--done" : ""}`}
        onClick={copy}
        title="Copy with its source"
        aria-label={copied ? "Copied" : "Copy with its source"}
      >
        {copied ? <IconCheck /> : <IconCopy />}
      </button>
    </li>
  );
}
