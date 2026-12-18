import { useEffect, useId, useMemo, useState, type FormEvent } from "react";
import PageModal from "../PageModal";
import { collectionLabel } from "../../lib/discovery";
import {
  cleanWatchQuery,
  fetchWatchSuggestions,
  WATCH_QUERY_MAX,
  WATCH_QUERY_MIN,
} from "../../hooks/useTopicWatches";
import { createWatch, updateWatch } from "../../lib/watchlistStore";
import type { WatchlistWatch } from "../../lib/watchlist";
import { WatchMark } from "./watchParts";
import WatchCollectionPicker from "./WatchCollectionPicker";

interface Props {
  /** Collections a watch can be kept for: the ones discovery knows. */
  collections: string[];
  /** Every watch the reader keeps, to count against the limit and to keep a
   *  topic from being offered twice for one collection. */
  watches: WatchlistWatch[];
  maxWatches: number;
  /** The collection to start on when adding. */
  initialCollection?: string | null;
  /** The watch being changed; absent when adding one. */
  editing?: WatchlistWatch | null;
  onDone: (collection: string) => void;
  onClose: () => void;
}

/**
 * Add a topic watch, or change one: the words, and the collection it is kept
 * for. A watch belongs to a collection because that is what keeps the right
 * words from the wrong field out of it, and where its matches are filed.
 *
 * The collection's own papers suggest a few topics (the light model, asked
 * once a week per collection); nothing is watched until the reader picks or
 * types one.
 */
export default function WatchTopicDialog({ collections, watches, maxWatches, initialCollection, editing, onDone, onClose }: Props) {
  // Until the reader picks one, the collection follows what is known: the
  // collections can arrive after the dialog opens (a link straight to it),
  // and the one it was opened for should still be the one it starts on.
  const [picked, setCollection] = useState<string | null>(null);
  const collection = picked
    ?? editing?.collection
    ?? (initialCollection != null && collections.includes(initialCollection) ? initialCollection : collections[0] ?? "");
  const [query, setQuery] = useState(editing?.query ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [suggestions, setSuggestions] = useState<{ collection: string; queries: string[] } | null>(null);
  const collectionLabelId = useId();

  // A watch whose collection has left the library still names it, so the
  // reader can see what they are moving it away from.
  const options = useMemo(
    () => (editing && !collections.includes(editing.collection) ? [editing.collection, ...collections] : collections),
    [collections, editing],
  );

  useEffect(() => {
    if (!collections.includes(collection)) return;
    let live = true;
    void fetchWatchSuggestions(collection).then((queries) => { if (live) setSuggestions({ collection, queries }); });
    return () => { live = false; };
  }, [collection, collections]);

  const watchedHere = useMemo(
    () => new Set(watches.filter((w) => w.collection === collection && w.id !== editing?.id).map((w) => w.query.toLowerCase())),
    [watches, collection, editing],
  );
  const loadingSuggestions = collections.includes(collection) && suggestions?.collection !== collection;
  // The topic picked from here stays in the list, marked, rather than
  // dropping out: a chip leaving would reflow the rows and move the dialog.
  const shownSuggestions = (suggestions?.collection === collection ? suggestions.queries : [])
    .filter((q) => !watchedHere.has(q.toLowerCase()));

  const atLimit = !editing && watches.length >= maxWatches;
  const clean = cleanWatchQuery(query);
  const duplicate = clean !== "" && watchedHere.has(clean.toLowerCase());
  const unchanged = !!editing && clean === editing.query && collection === editing.collection;
  const gone = !collections.includes(collection);
  const canSubmit = clean !== "" && !busy && !atLimit && !duplicate && !unchanged && !gone;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!canSubmit) return;
    setBusy(true);
    setError(null);
    try {
      if (editing) {
        await updateWatch(editing.id, {
          ...(clean !== editing.query ? { query: clean } : {}),
          ...(collection !== editing.collection ? { collection } : {}),
        });
      } else {
        await createWatch(collection, clean);
      }
      onDone(collection);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Something went wrong.");
      setBusy(false);
    }
  };

  return (
    <PageModal
      title={editing ? "Edit topic watch" : "Watch a topic"}
      icon={<WatchMark />}
      onClose={onClose}
      className="page-modal--watch"
      initialFocus=".watch-dialog__topic:not(:disabled)"
      sheet
    >
      <form className="watch-dialog" onSubmit={submit}>
        <p className="watch-dialog__lede">
          {editing
            ? "Changing the topic starts a fresh search: the papers it found so far are replaced."
            : "Describe a topic in a few words. New papers on it are collected here every day, and you'll get a note in your inbox."}
        </p>

        <label className="watch-dialog__field">
          <span className="watch-dialog__label">Topic</span>
          <input
            className="watch-dialog__input watch-dialog__topic"
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="e.g. open-vocabulary 3D segmentation"
            maxLength={WATCH_QUERY_MAX + 20}
            disabled={atLimit}
          />
        </label>
        {query.trim() !== "" && !clean && (
          <p className="watch-dialog__hint">A topic is {WATCH_QUERY_MIN} to {WATCH_QUERY_MAX} characters.</p>
        )}
        {duplicate && <p className="watch-dialog__hint">You already watch that topic for {collectionLabel(collection)}.</p>}

        <div className="watch-dialog__field">
          <span id={collectionLabelId} className="watch-dialog__label">Related collection</span>
          <WatchCollectionPicker
            value={collection}
            options={options}
            present={collections}
            onChange={setCollection}
            disabled={atLimit || options.length === 0}
            labelledBy={collectionLabelId}
          />
        </div>
        {!gone && (
          <p className="watch-dialog__hint">Its papers help tell what you mean, and papers you add from this topic go there.</p>
        )}
        {gone && options.length > 0 && (
          <p className="watch-dialog__hint">Pick a collection that is in your library: this one is gone, so the watch has nowhere to send its matches.</p>
        )}

        <section className="watch-dialog__section" aria-label="Suggested topics">
          <h3 className="watch-dialog__label">Suggested from {collectionLabel(collection)}</h3>
          <div className="watch-dialog__suggest-body">
            {gone ? (
              <p className="watch-dialog__muted">Suggestions come from a collection's own papers.</p>
            ) : loadingSuggestions ? (
              <p className="watch-dialog__muted" aria-busy="true">Reading this collection's papers…</p>
            ) : shownSuggestions.length === 0 ? (
              <p className="watch-dialog__muted">Nothing to suggest for this collection. Type a topic above.</p>
            ) : (
              <ul className="watch-dialog__chips">
                {shownSuggestions.map((q) => {
                  const picked = q.toLowerCase() === query.trim().toLowerCase();
                  return (
                    <li key={q}>
                      <button
                        type="button"
                        className={`watch-dialog__chip${picked ? " is-picked" : ""}`}
                        aria-pressed={picked}
                        onClick={() => setQuery(q)}
                        title="Use this topic (you can edit it before watching)"
                      >
                        {q}
                      </button>
                    </li>
                  );
                })}
              </ul>
            )}
          </div>
        </section>

        {atLimit && (
          <p className="watch-dialog__hint">You watch {maxWatches} topics, the most there can be. Stop watching one to add another.</p>
        )}
        {error && <p className="watch-dialog__error" role="alert">{error}</p>}

        <div className="watch-dialog__foot">
          <button type="button" className="wch-btn" onClick={onClose}>Cancel</button>
          <button type="submit" className="wch-btn wch-btn--primary" disabled={!canSubmit}>
            {busy ? (editing ? "Saving…" : "Searching…") : editing ? "Save changes" : "Watch topic"}
          </button>
        </div>
      </form>
    </PageModal>
  );
}
