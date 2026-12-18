import { useMemo, useState, type FormEvent } from "react";
import { useNavigate } from "react-router-dom";
import PageModal from "../PageModal";
import { useDocuments } from "../../lib/documentsStore";
import { authorPageUrl, splitAuthors } from "../../lib/authors";
import { normalizeText } from "../../lib/fuzzy";
import { matchAuthors, type AuthorMatch } from "../../lib/searchAuthors";
import { useAuthorIdentities, type IdentityState } from "../../hooks/useAuthorIdentities";
import { followAuthor } from "../../lib/watchlistStore";
import type { WatchlistAuthor } from "../../lib/watchlist";
import { IconCheck, IconPlus, IconSearch } from "../library/icons";
import { IconPerson } from "./watchParts";

interface Props {
  authors: WatchlistAuthor[];
  maxAuthors: number;
  onClose: () => void;
}

const SHOWN = 8;
const identityKey = (q: { name: string; doi?: string }) => `${(q.doi ?? "").toLowerCase()}|${q.name.toLowerCase()}`;

/**
 * The authors the library names most, newest paper first among equals: the
 * people a reader is likeliest to want news of, offered before they type.
 */
function frequentAuthors(docs: readonly { id: string; authors?: string | null; doi?: string | null; pub_year?: string | null }[]): AuthorMatch[] {
  const groups = new Map<string, AuthorMatch & { year: number }>();
  for (const d of docs) {
    if (!d.authors) continue;
    const year = parseInt(d.pub_year ?? "", 10) || 0;
    for (const raw of new Set(splitAuthors(d.authors))) {
      const key = normalizeText(raw);
      if (!key) continue;
      const g = groups.get(key);
      if (!g) {
        groups.set(key, { name: raw, key, docIds: [d.id], doi: d.doi || undefined, year: d.doi ? year : -1 });
      } else {
        g.docIds.push(d.id);
        if (d.doi && year >= g.year) { g.doi = d.doi; g.year = year; }
      }
    }
  }
  return [...groups.values()]
    .filter((g) => g.docIds.length > 1 && g.doi)
    .sort((a, b) => b.docIds.length - a.docIds.length || a.name.localeCompare(b.name));
}

/**
 * Follow an author. A bare name can be several people, so a follow is only
 * offered for a name the library can place: one printed on a paper it holds,
 * which says which researcher it is. Anyone else is looked up on their author
 * page, where the reader picks the right profile and follows from there.
 */
export default function FollowAuthorDialog({ authors, maxAuthors, onClose }: Props) {
  const navigate = useNavigate();
  const { documents } = useDocuments();
  const [query, setQuery] = useState("");

  const followedIds = useMemo(() => new Set(authors.map((a) => a.author_id)), [authors]);
  const followedNames = useMemo(() => new Set(authors.map((a) => normalizeText(a.name))), [authors]);

  const typed = query.trim();
  const rows = useMemo(() => {
    if (typed) return matchAuthors(documents, typed, SHOWN);
    return frequentAuthors(documents).filter((a) => !followedNames.has(a.key)).slice(0, SHOWN);
  }, [documents, typed, followedNames]);

  const queries = useMemo(() => rows.map((a) => ({ name: a.name, doi: a.doi })), [rows]);
  const identities = useAuthorIdentities(queries);
  const atLimit = authors.length >= maxAuthors;

  const lookUp = (e?: FormEvent) => {
    e?.preventDefault();
    if (!typed) return;
    navigate(authorPageUrl(typed));
  };

  return (
    <PageModal
      title="Follow an author"
      icon={<IconPerson />}
      onClose={onClose}
      className="page-modal--watch"
      initialFocus=".watch-dialog__search .watch-dialog__input"
      sheet
    >
      <div className="watch-dialog">
        <p className="watch-dialog__lede">
          New papers by the authors you follow are collected on this page every day, and you'll get a note in your
          inbox when some arrive.
        </p>

        <form className="watch-dialog__search" onSubmit={lookUp} role="search">
          <IconSearch />
          <input
            className="watch-dialog__input"
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search by name"
            aria-label="Author name"
          />
        </form>

        {atLimit && (
          <p className="watch-dialog__hint">You follow {maxAuthors} authors, the most there can be. Unfollow one to add another.</p>
        )}

        <section className="watch-dialog__section" aria-label={typed ? "Authors in your library" : "Suggested authors"}>
          <h3 className="watch-dialog__label">{typed ? "In your library" : "Most often in your library"}</h3>
          {rows.length === 0 ? (
            <p className="watch-dialog__muted">
              {typed ? "No one by that name is on a paper in your library." : "Authors appear here once your library names someone on more than one paper."}
            </p>
          ) : (
            <ul className="watch-dialog__list">
              {rows.map((a) => (
                <AuthorRow
                  key={a.key}
                  author={a}
                  identity={identities.get(identityKey({ name: a.name, doi: a.doi })) ?? null}
                  followedIds={followedIds}
                  followedNames={followedNames}
                  disabled={atLimit}
                />
              ))}
            </ul>
          )}
        </section>

        {typed && (
          <button type="button" className="watch-dialog__lookup" onClick={() => lookUp()}>
            <IconSearch />
            <span>Look up “{typed}” beyond your library</span>
            <span aria-hidden="true">→</span>
          </button>
        )}
      </div>
    </PageModal>
  );
}

function AuthorRow({ author, identity, followedIds, followedNames, disabled }: {
  author: AuthorMatch;
  identity: IdentityState;
  followedIds: ReadonlySet<string>;
  followedNames: ReadonlySet<string>;
  disabled: boolean;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const known = identity && identity !== "pending" ? identity : null;
  const following = known ? followedIds.has(known.id) : followedNames.has(author.key);
  const n = author.docIds.length;

  const follow = async () => {
    if (!known || busy) return;
    setBusy(true);
    setError("");
    try {
      await followAuthor({ author_id: known.id, name: known.name || author.name, affiliation: known.affiliation });
    } catch (e) {
      setError(e instanceof Error ? e.message : "Couldn't follow this author.");
    } finally {
      setBusy(false);
    }
  };

  return (
    <li className="watch-dialog__item">
      <span className="watch-dialog__who">
        <span className="watch-dialog__query">{author.name}</span>
        <span className="watch-dialog__meta">
          {error || [`${n} ${n === 1 ? "paper" : "papers"} here`, known?.affiliation].filter(Boolean).join(" · ")}
        </span>
      </span>
      {following ? (
        <span className="watch-dialog__done"><IconCheck />Following</span>
      ) : (
        <button
          type="button"
          className="wch-btn wch-btn--sm"
          onClick={() => void follow()}
          disabled={!known || busy || disabled}
          title={known ? `Follow ${author.name}`
            : identity === "pending" ? "Looking up who this is…"
            : "Can't tell which researcher this is from the papers here. Look them up instead."}
        >
          <IconPlus />{busy ? "Following…" : "Follow"}
        </button>
      )}
    </li>
  );
}
