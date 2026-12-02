import { useNavigate } from "react-router-dom";
import { useExampleImport } from "../hooks/useExampleImport";
import { useJobsOptional } from "../hooks/JobsContext";

/**
 * What the ask screens show an account with no papers.
 *
 * "New chat" is the loudest button in the app, so a new reader often lands
 * here before the library. It used to answer with a disabled field and a
 * link back — a dead end at the first click. This offers the same two ways
 * forward the empty library does, and starts the example shelf from here.
 */
export default function EmptyLibraryStart({ placement = "desktop" }: { placement?: "desktop" | "mobile" }) {
  const navigate = useNavigate();
  const jobs = useJobsOptional();
  const { state, start } = useExampleImport();
  const importing = !!jobs?.hasActiveImports || state.status === "running";
  const cls = `empty-start empty-start--${placement}`;

  if (importing) {
    return (
      <section className={cls} role="status">
        <div className="empty-start__copy">
          <p className="empty-start__title">Your papers are on their way</p>
          <p className="empty-start__body">Indexing. Usually under a minute.</p>
        </div>
        <div className="empty-start__actions">
          <button type="button" className="empty-start__btn" onClick={() => navigate("/library")}>See progress</button>
        </div>
      </section>
    );
  }

  return (
    <section className={cls} aria-label="Add papers to ask about">
      <div className="empty-start__copy">
        <p className="empty-start__title">Nothing to ask about yet</p>
        <p className="empty-start__body">
          Add papers, or load four examples.
        </p>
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
