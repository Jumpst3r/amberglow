import { useNavigate } from "react-router-dom";
import { useExampleImport } from "../hooks/useExampleImport";
import { useJobsOptional } from "../hooks/JobsContext";

/**
 * What the ask screens show an account with no papers.
 *
 * "New chat" is the loudest button in the app, so a new reader often lands
 * here before the library. This offers the same two ways forward the empty
 * library does, and starts the example shelf from here.
 */
export default function EmptyLibraryStart({ placement = "desktop" }: { placement?: "desktop" | "mobile" }) {
  const navigate = useNavigate();
  const jobs = useJobsOptional();
  const { state, start } = useExampleImport();
  const importing = !!jobs?.hasActiveImports || state.status === "running";
  const cls = `empty-start empty-start--${placement}`;

  // The example shelf is several papers before any of them has a card.
  const one = state.status !== "running" && jobs?.placeholderCards.length === 1;

  if (importing) {
    return (
      <section className={cls} role="status">
        <div className="empty-start__copy">
          <p className="empty-start__title">{one ? "Your paper is on its way" : "Your papers are on their way"}</p>
          <p className="empty-start__body">You can ask about {one ? "it" : "them"} in about a minute.</p>
        </div>
        <div className="empty-start__actions">
          <button type="button" className="empty-start__btn" onClick={() => navigate("/library")}>See progress</button>
        </div>
      </section>
    );
  }

  return (
    <section className={cls} aria-label="Get started">
      <div className="empty-start__copy">
        <p className="empty-start__title">Nothing to ask about yet</p>
      </div>
      <div className="empty-start__actions">
        <button
          type="button"
          className="empty-start__btn empty-start__btn--primary"
          onClick={() => navigate("/library", { state: { workspaceImportMode: "pdf" } })}
        >
          Add papers
        </button>
        <button
          type="button"
          className="empty-start__btn"
          onClick={() => { start(); navigate("/library"); }}
        >
          Load example papers
        </button>
      </div>
    </section>
  );
}
