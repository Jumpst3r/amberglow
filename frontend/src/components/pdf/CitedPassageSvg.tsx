import { rotationTransform, type CitedOutline } from "./citedPassage";

/**
 * The outline drawn over a rendered page (styled by `.cited-passage`).
 * `flash` plays a short pulse when it mounts: a citation that moved the open
 * paper (or pointed at the passage already on screen) shows where it landed.
 * The caller re-keys it to play the pulse again.
 */
export default function CitedPassageSvg({ outline, rotate, flash = false }: { outline: CitedOutline; rotate: number; flash?: boolean }) {
  const view = rotationTransform(rotate, outline.width, outline.height);
  return (
    <svg className={`cited-passage${flash ? " cited-passage--flash" : ""}`} viewBox={`0 0 ${view.width} ${view.height}`} preserveAspectRatio="none" aria-hidden="true">
      <g transform={view.transform}>
        {outline.paths.map((d, k) => <path key={k} d={d} />)}
      </g>
    </svg>
  );
}
