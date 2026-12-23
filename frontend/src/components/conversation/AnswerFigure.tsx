import { useContext, useId, useState } from "react";
import RichText from "../RichText";
import { FigureImageContext, captionText } from "../../lib/figures";
import type { Source, SourceFigure } from "../../types/conversation";

/** Captions longer than this start cut to a few lines. */
const LONG_CAPTION = 260;
/** Images are stored at 200 dpi; this shows print a little larger than on
 *  paper, so labels set in 6 pt stay legible. */
const CSS_PX_PER_PIXEL = 0.65;
const MAX_HEIGHT = 560;

/**
 * A figure or table of a paper, shown in an answer as printed: the image, its
 * caption, and the paper and page it is from. A click on the image opens the
 * PDF there, like a citation.
 */
export default function AnswerFigure({ source, onOpen }: {
  source: Source & { figure: SourceFigure };
  onOpen: () => void;
}) {
  const { figure } = source;
  const imageUrl = useContext(FigureImageContext);
  const [failed, setFailed] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const captionId = useId();
  const paper = source.description || source.file_name;
  const caption = captionText(figure);
  const long = caption.length > LONG_CAPTION;
  const { width, height } = figure;
  const sized = width > 0 && height > 0;

  return (
    <figure className={`answer-figure answer-figure--${figure.kind === "table" ? "table" : "figure"}`}>
      {failed ? (
        <p className="answer-figure__missing">This image could not be loaded.</p>
      ) : (
        <button
          type="button"
          className="answer-figure__image"
          onClick={onOpen}
          aria-label={`Open ${figure.label} of ${paper} in the PDF, page ${source.page}`}
          title="Open in the PDF"
        >
          <img
            src={imageUrl(source.doc_id, figure.key)}
            alt={figure.label}
            aria-describedby={captionId}
            width={sized ? width : undefined}
            height={sized ? height : undefined}
            style={sized ? { maxWidth: Math.round(Math.min(width * CSS_PX_PER_PIXEL, (MAX_HEIGHT * width) / height)) } : undefined}
            decoding="async"
            onError={() => setFailed(true)}
          />
        </button>
      )}
      <figcaption id={captionId}>
        <p className={`answer-figure__caption${long && !expanded ? " answer-figure__caption--cut" : ""}`}>
          <strong>{figure.label}</strong>
          {caption && <> <RichText text={caption} mode="math" /></>}
        </p>
        <p className="answer-figure__source">
          <button type="button" className="answer-figure__paper" onClick={onOpen}>
            <span>{paper}</span>
            <span className="answer-figure__page">p. {source.page}</span>
          </button>
          {long && (
            <button type="button" className="answer-figure__more" onClick={() => setExpanded((v) => !v)} aria-expanded={expanded}>
              {expanded ? "Shorter caption" : "Full caption"}
            </button>
          )}
        </p>
      </figcaption>
    </figure>
  );
}
