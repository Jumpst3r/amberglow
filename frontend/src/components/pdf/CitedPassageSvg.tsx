import { rotationTransform, type CitedOutline } from "./citedPassage";

/** The outline drawn over a rendered page (styled by `.cited-passage`). */
export default function CitedPassageSvg({ outline, rotate }: { outline: CitedOutline; rotate: number }) {
  const view = rotationTransform(rotate, outline.width, outline.height);
  return (
    <svg className="cited-passage" viewBox={`0 0 ${view.width} ${view.height}`} preserveAspectRatio="none" aria-hidden="true">
      <g transform={view.transform}>
        {outline.paths.map((d, k) => <path key={k} d={d} />)}
      </g>
    </svg>
  );
}
