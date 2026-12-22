import { useState } from "react";
import { getCollectionColor } from "../../lib/collectionColors";
import type { GraphNode } from "../../lib/paperGraph";

/**
 * The small pieces every card on the citation map is made of: a paper's dot
 * as the canvas draws it, and a list of papers that are each a way to walk on.
 */

/** A paper's dot as the map draws it: collection colour, grey, or hollow. */
export function NodeDot({ node }: { node: GraphNode }) {
  if (!node.in_library) {
    return <span className={`dsc-mapdot dsc-mapdot--${node.kind}`} aria-hidden="true" />;
  }
  return (
    <span
      className="dsc-mapdot"
      style={{ background: getCollectionColor(node.collection).solid }}
      aria-hidden="true"
    />
  );
}

/** Papers as a list of ways to walk on: each row selects that paper. */
export function PaperList({ ids, byId, preview, onChoose }: {
  ids: readonly string[];
  byId: Map<string, GraphNode>;
  preview: number;
  onChoose: (id: string) => void;
}) {
  const [all, setAll] = useState(false);
  const shown = all ? ids : ids.slice(0, preview);
  return (
    <>
      <ul className="dsc-mapcard__list">
        {shown.map((id) => {
          const node = byId.get(id);
          if (!node) return null;
          return (
            <li key={id}>
              <button type="button" className="dsc-mapcard__paper" onClick={() => onChoose(id)} title={node.title}>
                <NodeDot node={node} />
                <span className="dsc-mapcard__paper-title">{node.title || "Untitled paper"}</span>
                {node.year && <span className="dsc-mapcard__paper-year">{node.year}</span>}
              </button>
            </li>
          );
        })}
      </ul>
      {ids.length > preview && (
        <button type="button" className="discover-import-retry dsc-mapcard__more" onClick={() => setAll((v) => !v)}>
          {all ? "Show fewer" : `Show all ${ids.length.toLocaleString()}`}
        </button>
      )}
    </>
  );
}
