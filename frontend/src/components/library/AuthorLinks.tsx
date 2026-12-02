import { Link } from "react-router-dom";
import { authorPageUrl, familyName, splitAuthors } from "../../lib/authors";

/** Renders a comma-separated author string as individual links into the
 *  author-discovery page. `max` truncates with "et al." when set. Clicks stop
 *  propagation so the links work inside clickable cards/rows. When
 *  `onAuthorClick` is supplied each name becomes a button that swaps the author
 *  in place (e.g. inside the docked author panel) instead of routing.
 *
 *  `doi` is the paper these authors wrote. It travels with the click, because
 *  a name alone is shared by many people and the paper says which one. */
export default function AuthorLinks({ authors, doi, max = 0, className, onAuthorClick, familyOnly = false, literal }: { literal?: ReadonlySet<string>; authors: string; doi?: string | null; max?: number; className?: string; onAuthorClick?: (name: string, doi?: string) => void; familyOnly?: boolean }) {
  const names = splitAuthors(authors);
  if (names.length === 0) return null;
  const truncated = max > 0 && names.length > max;
  const shown = truncated ? names.slice(0, max) : names;
  return (
    <span className={className}>
      {shown.map((name, i) => (
        <span key={`${name}-${i}`}>
          {onAuthorClick ? (
            <button
              type="button"
              className="author-link author-link--btn"
              title={`See other papers by ${name}`}
              onClick={(e) => { e.stopPropagation(); onAuthorClick(name, doi || undefined); }}
            >
              {familyOnly ? familyName(name, literal) : name}
            </button>
          ) : (
            <Link
              to={authorPageUrl(name, doi)}
              className="author-link"
              title={`See other papers by ${name}`}
              onClick={(e) => e.stopPropagation()}
            >
              {familyOnly ? familyName(name, literal) : name}
            </Link>
          )}
          {i < shown.length - 1 ? (familyOnly && shown.length === 2 && !truncated ? " & " : ", ") : ""}
        </span>
      ))}
      {/* "Seto et al." — no comma before "et al." after a single name. */}
      {truncated && (shown.length === 1 ? " et al." : ", et al.")}
    </span>
  );
}
