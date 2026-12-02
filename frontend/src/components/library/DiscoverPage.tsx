import { useCallback, useMemo, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { useCitingPapersBackfill, useDiscoveryCollections } from "../../hooks/useDiscovery";
import { useIsPhone } from "../../hooks/useMediaQuery";
import { chipUrl, type DiscoverChip } from "../../lib/discoverSegment";
import DiscoverCollectionPicker from "./DiscoverCollectionPicker";
import DiscoverDigest from "./DiscoverDigest";
import DiscoverFeed from "./DiscoverFeed";
import DiscoverPhoneShell from "./DiscoverPhoneShell";

/**
 * Paper discovery, in two steps: choose a collection, then read its
 * recommendations.
 *
 * This component is only the switch between them. Which one is showing lives in
 * the URL rather than in state, so the browser's back button leaves a feed the
 * way the reader expects, a collection can be linked to, and a reload lands
 * where they were.
 *
 * The `collection` parameter carries a collection's own name, and the unfiled
 * bucket's name is the empty string — which is why an absent parameter and an
 * empty one have to mean different things here. `?collection=` opens the
 * unfiled papers; no parameter at all is the picker.
 */
export default function DiscoverPage() {
  const [params, setParams] = useSearchParams();
  const chosen = params.get("collection");
  // A library paper to pick out on the map, from "Show on discovery map".
  const paper = params.get("paper");
  // A recommended paper to open in the feed, from the phone's front page.
  const openDoi = params.get("open");
  const isPhone = useIsPhone();
  const navigate = useNavigate();

  const { collections, loading, error, reload } = useDiscoveryCollections();

  // Bumped when the backfill turns up citation data that wasn't there before.
  // The picker refreshes through its own reload; an open feed watches this.
  const [refreshKey, setRefreshKey] = useState(0);
  const onFilled = useCallback(() => {
    setRefreshKey((k) => k + 1);
    void reload();
  }, [reload]);
  const backfilling = useCitingPapersBackfill(onFilled);

  const collectionNames = useMemo(() => collections.map((c) => c.name), [collections]);

  const open = useCallback(
    (name: string) => setParams({ collection: name }),
    [setParams]
  );
  // Coming back re-reads the collections. A visit changes what is waiting in
  // the one that was open — papers hidden, papers sent to the library — and a
  // picker still advertising the count from before the visit is the surface
  // forgetting what the reader just did.
  const back = useCallback(() => {
    setParams({});
    void reload();
  }, [setParams, reload]);

  // On a phone the tab is one screen narrowed by chips: the front page of
  // every source, or one collection's feed under the same head.
  const openChip = useCallback((c: DiscoverChip) => {
    navigate(chipUrl(c), { replace: true });
    window.scrollTo({ top: 0 });
  }, [navigate]);
  if (isPhone) {
    const active: DiscoverChip = chosen === null ? { kind: "all" } : { kind: "collection", name: chosen };
    const head = <DiscoverPhoneShell active={active} collections={collections} />;
    if (chosen === null) {
      return (
        <div className="discover-page dsc-phone">
          {head}
          <DiscoverDigest collectionNames={collectionNames} onOpenChip={openChip} />
        </div>
      );
    }
    return (
      <DiscoverFeed
        key={chosen}
        collection={chosen}
        collectionNames={collectionNames}
        onBack={back}
        refreshKey={refreshKey}
        phoneHead={head}
        initialDoi={openDoi}
      />
    );
  }

  if (chosen === null) {
    return (
      <DiscoverCollectionPicker
        collections={collections}
        collectionNames={collectionNames}
        loading={loading}
        error={error}
        backfilling={backfilling}
        refreshKey={refreshKey}
        onOpen={open}
        focusPaperId={paper}
      />
    );
  }

  return (
    <DiscoverFeed
      // A different collection is a different question, and none of the feed's
      // reading state (open paper, page, filters) means anything under the new
      // one. Remounting is the honest way to say so.
      key={chosen}
      collection={chosen}
      collectionNames={collectionNames}
      onBack={back}
      refreshKey={refreshKey}
      initialDoi={openDoi}
    />
  );
}
