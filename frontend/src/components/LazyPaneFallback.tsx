/** Placeholder while a lazily fetched pane's code arrives: holds the space and
 *  says it is busy, without a spinner that would flash on a warm cache. */
export default function LazyPaneFallback() {
  return <div className="lazy-pane-fallback" aria-busy="true" />;
}
