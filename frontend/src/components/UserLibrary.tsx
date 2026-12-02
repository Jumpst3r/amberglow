import ErrorBoundary from "./ErrorBoundary";
import { useCallback, useEffect, useState } from "react";
import { ensureDocumentsLoaded, refreshDocuments, refreshDocumentsIfChanged, useDocuments } from "../lib/documentsStore";
import { useTrailingThrottle, useUserEvents } from "../lib/userEvents";
import { LibraryEventGate } from "../lib/libraryEventGate";
import { Routes, Route, Navigate, useParams } from "react-router-dom";
import LibraryPage from "./LibraryPage";
import AuthorDiscoverPage from "./library/AuthorDiscoverPage";
import DiscoverPage from "./library/DiscoverPage";
import WatchesPage from "./watches/WatchesPage";
import type { LibraryPageProps } from "../types/library";
import type { SharedCollection, CollectionDetail, CollectionFolder } from "../lib/sharing";

/**
 * The library shell: it owns the document list and collection names, keeps them
 * fresh, and routes between the library view, the discovery feed, the watching
 * page and author lookup. The surfaces themselves live under ./library.
 */

interface UserLibraryProps {
  onCollectionsChange?: () => void;
  collectionDetails?: CollectionDetail[];
  collectionFolders?: CollectionFolder[];
  sharedCollections?: SharedCollection[];
  collections?: string[];
  /** Chats this account has; null until the list has been heard from. */
  conversationCount?: number | null;
}

/** The first "library" event after a quiet spell is checked after a second,
 *  so a collaborator's upload shows up at once. Events that keep coming (a
 *  metadata backfill or enrichment touching paper after paper) fold into one
 *  check per 30s, no more often than the poll this replaced: every check in
 *  such a stream finds the list moved and downloads all of it. */
const LIBRARY_EVENT_INTERVAL_MS = 30_000;
const LIBRARY_EVENT_DELAY_MS = 1_000;

function LibraryRoute(props: LibraryPageProps) {
  const { docId } = useParams<{ docId: string }>();
  return <LibraryPage {...props} routeDocId={docId ?? null} />;
}

export default function UserLibrary({ onCollectionsChange, collectionDetails = [], collectionFolders = [], sharedCollections = [], collections = [], conversationCount = null }: UserLibraryProps) {
  // The shell already fetched the list at sign-in; this reads the same copy.
  // Opening the library costs a fingerprint check, not another download.
  const { documents: allDocuments, settled, error: docsError } = useDocuments();
  useEffect(() => { ensureDocumentsLoaded(); }, []);

  // Collection names come from the shell, which owns /api/user/collections.
  const fetchCollections = useCallback(() => { onCollectionsChange?.(); }, [onCollectionsChange]);

  // Keep the list current with changes made elsewhere: uploads by
  // collaborators into collections this reader owns, the worker finishing a
  // paper, another tab. The live stream says when the list moved ("library",
  // sent by a database trigger), and the reaction is the cheap fingerprint
  // check, which downloads the list only if it really changed, so the
  // reader's own edits (already refreshed) cost nothing more.
  //
  // Nothing polls. Every (re)connect snapshot also checks, which covers a
  // gap while the stream was down and, since the stream pauses while the tab
  // is hidden, the tab being shown again.
  const refetchIfChanged = useCallback(() => { void refreshDocumentsIfChanged(); }, []);
  const refetchSoon = useTrailingThrottle(refetchIfChanged, LIBRARY_EVENT_INTERVAL_MS, LIBRARY_EVENT_DELAY_MS);
  // While the citation-count job runs, its "library" events are held back
  // and checked once when it ends (see LibraryEventGate).
  const [gate] = useState(() => new LibraryEventGate(refetchIfChanged, refetchSoon));
  useUserEvents({
    library: () => gate.onLibrary(),
    snapshot: (snap) => { gate.onCitation(snap.citation); refetchIfChanged(); },
    job: (ev) => gate.onCitation(ev.citation),
  });

  // Stable identities: LibraryPage publishes these to the sidebar tree, and a
  // new function each render re-published (and re-rendered the app) each time.
  const onDocumentsChange = useCallback(() => {
    void refreshDocuments();
    fetchCollections();
  }, [fetchCollections]);
  const retryLoad = useCallback(() => { void refreshDocuments(); }, []);

  const libraryPageProps: LibraryPageProps = {
    documents: allDocuments,
    collections,
    collectionDetails,
    collectionFolders,
    sharedCollections,
    onDocumentsChange,
    onCollectionsChange: onDocumentsChange,
    isLoading: !settled,
    loadError: docsError,
    onRetryLoad: retryLoad,
    conversationCount,
  };

  return (
    <main className="console-content-full">
      <ErrorBoundary label="The library" variant="page">
      <Routes>
        <Route
          index
          element={<LibraryRoute {...libraryPageProps} />}
        />
        <Route path="doc/:docId" element={<LibraryRoute {...libraryPageProps} />} />
        {/* Discovery derives its own collection view from the server, over the
            same document set the feed was built from — the library list here
            and the discovery backend disagreed about which documents count,
            which is how collections went missing from the filter bar. */}
        <Route path="citations" element={<DiscoverPage />} />
        {/* Topic watches and followed authors: standing requests, and what
            they found, on a page of their own. */}
        <Route path="watches" element={<WatchesPage />} />
        <Route path="jobs" element={<Navigate to="/library" replace />} />
        <Route path="author/:name" element={<AuthorDiscoverPage documents={allDocuments} />} />
        <Route path="*" element={<Navigate to="/library" replace />} />
      </Routes>
      </ErrorBoundary>
    </main>
  );
}
