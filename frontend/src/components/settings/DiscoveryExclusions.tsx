import { useEffect, useState } from "react";
import { loadDiscoveryExclusions, onDiscoveryExclusions, setDiscoveryExcluded } from "../../lib/discoveryExclusions";
import { FlashFor, Row } from "./ui";
import { useFlash } from "./useFlash";

/**
 * The collections taken out of discovery from the library's picks menu, each
 * with a button that puts it back. Their own shelves show no picks to do it
 * from. Nothing is drawn while there are none.
 */
export default function DiscoveryExclusions() {
  const [collections, setCollections] = useState<string[]>([]);
  const [saving, setSaving] = useState<string | null>(null);
  const { flash, say } = useFlash();

  useEffect(() => {
    let live = true;
    void loadDiscoveryExclusions().then((list) => { if (live) setCollections(list); }).catch(() => undefined);
    const off = onDiscoveryExclusions((list) => { if (live) setCollections(list); });
    return () => { live = false; off(); };
  }, []);

  const putBack = async (collection: string) => {
    setSaving(collection);
    try {
      await setDiscoveryExcluded(collection, false);
    } catch {
      say(collection, "error", "Couldn't save that. Try again.");
    } finally {
      setSaving(null);
    }
  };

  return collections.map((collection) => (
    <Row
      key={collection}
      label={collection.split("/").join(" / ")}
      help="Not shown in discovery, including its sub-collections."
      control={
        <button
          type="button"
          className="settings-btn"
          aria-label={`Show discovery picks for ${collection}`}
          disabled={saving !== null}
          onClick={() => void putBack(collection)}
        >
          Show picks
        </button>
      }
    >
      <FlashFor flash={flash} at={collection} />
    </Row>
  ));
}
