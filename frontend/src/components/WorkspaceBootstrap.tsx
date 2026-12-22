import { useEffect, useMemo, useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { useExtension } from "../hooks/useExtension";
import { useLibraryScope } from "../hooks/LibraryScopeContext";
import { findSharedCollection } from "../lib/sharing";
import { authFetch } from "../lib/authFetch";
import { overlayLinkState } from "../lib/overlayRoutes";
import { firstQuestionState, isIndexed } from "../lib/firstQuestion";
import { libraryNextStep, readNextStepDismissed } from "../lib/libraryNextStep";

type ImportMode = "pdf" | "zotero";

interface Props {
  /** A completed conversation shows that retrieval is working. */
  conversationCount: number;
  /** The narrow version sits in Ask, where there is no desktop sidebar. */
  placement?: "sidebar" | "mobile";
  /** Kept secondary: identity helps collaboration, but is never a gate. */
  profileIncomplete?: boolean;
}

interface BootstrapPreference {
  dismissed?: boolean;
}

function bootstrapPreference(): Promise<BootstrapPreference> {
  return authFetch("/api/user/preferences/tour-dismissed", { credentials: "include" })
    .then((res) => (res.ok ? res.json() : {}))
    .catch(() => ({}));
}

/**
 * A compact map of the interfaces available to a research workspace.
 *
 * This deliberately is not a completion checklist: Capture and Automation
 * stay useful options after a reader has a corpus and has proved retrieval.
 */
export default function WorkspaceBootstrap({
  conversationCount,
  placement = "sidebar",
  profileIncomplete = false,
}: Props) {
  const navigate = useNavigate();
  const location = useLocation();
  const { documents, sharedCollections, scope, setScope } = useLibraryScope();
  const { detected: extensionDetected } = useExtension();
  const [loaded, setLoaded] = useState(false);
  const [dismissed, setDismissed] = useState(false);
  // The sidebar is already a dense navigation surface. Keep setup available,
  // but let the collection tree remain the primary thing users see.
  const [collapsed, setCollapsed] = useState(placement === "sidebar");
  const touchedCollapse = useRef(false);

  useEffect(() => {
    let live = true;
    void bootstrapPreference().then((prefs) => {
      if (!live) return;
      setDismissed(prefs.dismissed === true);
      setLoaded(true);
    });
    return () => { live = false; };
  }, []);

  const sharedScopeId = scope.startsWith("shared:") ? scope.slice("shared:".length) : null;
  const scopedShared = sharedScopeId ? findSharedCollection(sharedCollections, sharedScopeId) : undefined;
  const primaryShared = scopedShared ?? sharedCollections[0];
  const hasOwnCorpus = documents.length > 0;
  const hasSharedCorpus = sharedCollections.length > 0;
  const hasCorpus = hasOwnCorpus || hasSharedCorpus;
  const hasRetrieval = conversationCount > 0;
  const sharedOnly = !hasOwnCorpus && hasSharedCorpus;
  // A newly accepted collection remains the current context even for someone
  // who already has private papers. The next suggested question must not
  // silently jump back to their personal corpus.
  const sharedContext = scopedShared ?? (sharedOnly ? primaryShared : undefined);

  // Once retrieval has happened the panel recedes to a one-line status unless
  // the reader explicitly opened it.
  useEffect(() => {
    if (loaded && hasRetrieval && !touchedCollapse.current) setCollapsed(true);
  }, [loaded, hasRetrieval]);

  const corpusLabel = useMemo(() => {
    if (sharedContext) return `Shared: ${sharedContext.name}`;
    if (hasOwnCorpus) return `${documents.length} ${documents.length === 1 ? "paper" : "papers"} in your library`;
    return "No papers yet";
  }, [sharedContext, hasOwnCorpus, documents.length]);

  const openImport = (mode: ImportMode) => {
    navigate("/library", { state: { workspaceImportMode: mode } });
  };

  const openSharedCollection = () => {
    if (!primaryShared) return;
    setScope(`shared:${primaryShared.id}`);
    navigate("/library");
  };

  // Named and scoped: a question about one indexed paper, the example shelf,
  // or the shared collection in view — never "this paper" across everything.
  const firstQuestion = firstQuestionState(
    documents,
    sharedContext ? { id: sharedContext.id, name: sharedContext.name } : undefined,
  );
  const hasIndexed = !!sharedContext || documents.some(isIndexed);

  const askFirstQuestion = () => {
    if (!firstQuestion) return;
    navigate("/conversation/pending", { state: firstQuestion });
  };

  // Settings is an overlay on a desktop viewport: carry the background so
  // closing it comes back here rather than resetting the library.
  const openSettings = (to: string) => navigate(to, { state: overlayLinkState(location) });

  const dismiss = () => {
    setDismissed(true);
    void authFetch("/api/user/preferences/tour-dismissed", {
      method: "POST",
      credentials: "include",
    });
  };

  if (!loaded || dismissed) return null;
  // With nothing in the library, the library page itself is the getting-started
  // panel; a second copy in the sidebar only repeats it.
  // Likewise while the library offers the reader's next step under the list
  // (LibraryNextStep: the first question, then ways to bring more papers in).
  // One getting-started surface at a time; this one returns once that panel
  // has been waved away or outgrown.
  const libraryOffersNextStep = hasOwnCorpus && !sharedContext && (
    !hasRetrieval || libraryNextStep({ documents, conversationCount, dismissed: readNextStepDismissed() }) !== null
  );
  if (placement === "sidebar" && (!hasCorpus || libraryOffersNextStep)) return null;

  const recommendation = !hasCorpus
    ? "Add your first papers."
    : !hasRetrieval
      ? (hasIndexed ? "Ask your first question." : documents.length === 1 ? "Your paper is being prepared." : "Your papers are being prepared.")
      : "Setup complete.";

  return (
    <section className={`workspace-bootstrap workspace-bootstrap--${placement}${collapsed ? " workspace-bootstrap--collapsed" : ""}`} aria-label="Getting started">
      <div className="workspace-bootstrap__head">
        <button
          type="button"
          className="workspace-bootstrap__title"
          onClick={() => {
            touchedCollapse.current = true;
            setCollapsed((open) => !open);
          }}
          aria-expanded={!collapsed}
        >
          Getting started
          <svg className="workspace-bootstrap__chevron" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <polyline points="6 9 12 15 18 9" />
          </svg>
        </button>
        {!collapsed && (
          <button type="button" className="workspace-bootstrap__hide" onClick={dismiss}>
            Hide
          </button>
        )}
      </div>

      {collapsed ? (
        firstQuestion && !hasRetrieval ? (
          // The one next step, one click away: after the example shelf or a
          // first upload finishes, this is where the reader is pointed —
          // quietly, in the panel, rather than a banner over the library.
          <button type="button" className="workspace-bootstrap__summary workspace-bootstrap__summary--action" onClick={askFirstQuestion}>
            {recommendation}
          </button>
        ) : (
          <p className="workspace-bootstrap__summary">{recommendation}</p>
        )
      ) : (
        <>
          <div className="workspace-bootstrap__rows">
            <div className="workspace-bootstrap__row">
              <div className="workspace-bootstrap__row-copy">
                <span className="workspace-bootstrap__label">Papers</span>
                <span className="workspace-bootstrap__status">{corpusLabel}</span>
              </div>
              {!hasCorpus ? (
                <div className="workspace-bootstrap__actions">
                  <button type="button" onClick={() => openImport("pdf")}>Upload PDFs</button>
                  <button type="button" onClick={() => openImport("zotero")}>Import from Zotero</button>
                </div>
              ) : sharedOnly && primaryShared && scope !== `shared:${primaryShared.id}` ? (
                <button type="button" className="workspace-bootstrap__action" onClick={openSharedCollection}>Open</button>
              ) : null}
            </div>

            <div className="workspace-bootstrap__row">
              <div className="workspace-bootstrap__row-copy">
                <span className="workspace-bootstrap__label">First question</span>
                <span className="workspace-bootstrap__status">{hasRetrieval ? "Asked" : !hasCorpus ? "Available once you add papers" : firstQuestion ? "Get a cited answer" : "Available once indexing finishes"}</span>
              </div>
              {firstQuestion && !hasRetrieval && (
                <button type="button" className="workspace-bootstrap__action" onClick={askFirstQuestion}>Ask</button>
              )}
            </div>

            <div className="workspace-bootstrap__row workspace-bootstrap__row--optional">
              <div className="workspace-bootstrap__row-copy">
                <span className="workspace-bootstrap__label">Browser</span>
                <span className="workspace-bootstrap__status">{extensionDetected ? "Browser extension connected" : "Browser extension · optional"}</span>
              </div>
              {!extensionDetected && <button type="button" className="workspace-bootstrap__action" onClick={() => openSettings("/settings/extension")}>Install</button>}
            </div>

            <div className="workspace-bootstrap__row workspace-bootstrap__row--optional">
              <div className="workspace-bootstrap__row-copy">
                <span className="workspace-bootstrap__label">AI agent</span>
                <span className="workspace-bootstrap__status">Claude or any MCP client · optional</span>
              </div>
              <button type="button" className="workspace-bootstrap__action" onClick={() => openSettings("/settings/mcp")}>Connect</button>
            </div>
          </div>
          {profileIncomplete && (
            <button
              type="button"
              className="workspace-bootstrap__profile"
              onClick={() => openSettings("/settings/profile")}
            >
              Add your name and research field
            </button>
          )}
        </>
      )}
    </section>
  );
}
