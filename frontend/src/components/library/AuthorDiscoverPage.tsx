import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import { authorPageUrl } from "../../lib/authors";
import AuthorDiscoverPanel from "./AuthorDiscoverPanel";

interface Props {
  documents: { doi: string }[];
}

/**
 * Standalone route (`/library/author/:name`) for deep links and direct
 * navigation. The split-view library renders {@link AuthorDiscoverPanel}
 * inline beside an open paper instead of routing here. Both share the panel.
 */
export default function AuthorDiscoverPage({ documents }: Props) {
  const { name } = useParams<{ name: string }>();
  const navigate = useNavigate();
  const author = name ? decodeURIComponent(name) : "";
  // The paper the name was read off, which says which person of that name.
  const [params] = useSearchParams();
  const paperDoi = params.get("doi") ?? undefined;

  return (
    <AuthorDiscoverPanel
      // A different author, or the same name on a different paper, is a
      // different lookup: start the panel over.
      key={`${author}\n${paperDoi ?? ""}`}
      author={author}
      paperDoi={paperDoi}
      documents={documents}
      onChangeAuthor={(next, doi) => { navigate(authorPageUrl(next, doi)); }}
      onClose={() => navigate("/library")}
      standalone
    />
  );
}
