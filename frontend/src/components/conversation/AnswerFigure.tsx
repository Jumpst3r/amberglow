import { useContext, useId, useState, type CSSProperties } from "react";
import RichText from "../RichText";
import { FigureImageContext, captionRoom, captionText, figureSize } from "../../lib/figures";
import { knownGround, readGround, rememberChoice, rememberRead, type Ground } from "../../lib/figureGround";
import { AskAboutContext, aboutFigure } from "../../lib/askAbout";
import type { Source, SourceFigure } from "../../types/conversation";

/** Captions longer than this start cut to a few lines. */
const LONG_CAPTION = 420;

export interface FigureItem {
  source: Source & { figure: SourceFigure };
  onOpen: () => void;
}

/** A length at the default text size, as one that follows the reader's. */
const em = (px: number) => `${Math.round((px / 16) * 100) / 100}em`;

/** The figures and tables one part of an answer shows: one set into the
 *  column, several side by side where they fit. */
export default function AnswerFigures({ items }: { items: FigureItem[] }) {
  if (items.length === 1) return <AnswerFigure {...items[0]} />;
  return (
    <div className="answer-figures">
      {items.map((item) => (
        <AnswerFigure key={`${item.source.doc_id}/${item.source.figure.key}`} {...item} />
      ))}
    </div>
  );
}

/**
 * A figure or table of a paper, as printed: the image, its caption, and the
 * paper and page it is from. A click on the image opens the PDF there, like a
 * citation. How large it is follows from its shape (figureSize); where the
 * caption goes, from the width of the column (.answer-figure). In dark mode
 * line art is shown light on dark and the rest on white paper (figureGround);
 * the reader can switch either.
 */
function AnswerFigure({ source, onOpen }: FigureItem) {
  const { figure } = source;
  const imageUrl = useContext(FigureImageContext);
  const askAbout = useContext(AskAboutContext);
  const src = imageUrl(source.doc_id, figure.key);
  const [ground, setGround] = useState<Ground | null>(() => knownGround(src));
  const [failed, setFailed] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const captionId = useId();
  const paper = source.description || source.file_name;
  const caption = captionText(figure);
  const long = caption.length > LONG_CAPTION;
  const size = figureSize(figure);
  const style = size
    ? {
        "--figure-width": em(size.width),
        "--figure-paired": em(size.paired),
        "--figure-share": size.paired,
        "--figure-least": em(size.least),
        // In rem: the caption keeps its size when the reader enlarges the text.
        "--caption-room": `${captionRoom(Math.min(caption.length, LONG_CAPTION), size, figure) / 16}rem`,
      } as CSSProperties
    : undefined;

  const onLoad = (img: HTMLImageElement) => {
    // Another copy of the figure may have been read, or switched, before.
    if (!knownGround(src)) rememberRead(src, readGround(img));
    setGround(knownGround(src));
  };
  const switchGround = () => {
    const next = ground === "dark" ? "paper" : "dark";
    rememberChoice(src, next);
    setGround(next);
  };

  return (
    <figure className={`answer-figure answer-figure--${ground ?? "unread"}`} style={style}>
      {failed ? (
        <p className="answer-figure__missing">This image could not be loaded.</p>
      ) : (
        <div className="answer-figure__frame">
          <button
            type="button"
            className="answer-figure__image"
            onClick={onOpen}
            aria-label={`Open ${figure.label} of ${paper} in the PDF, page ${source.page}`}
            title="Open in the PDF"
          >
            <img
              src={src}
              alt={figure.label}
              aria-describedby={captionId}
              width={size ? figure.width : undefined}
              height={size ? figure.height : undefined}
              decoding="async"
              onLoad={(e) => onLoad(e.currentTarget)}
              onError={() => setFailed(true)}
            />
          </button>
        </div>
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
          {askAbout && (
            <button type="button" className="answer-figure__more" onClick={() => askAbout(aboutFigure(source))} aria-label={`Ask about ${figure.label}`}>
              Ask about this
            </button>
          )}
          {long && (
            <button type="button" className="answer-figure__more" onClick={() => setExpanded((v) => !v)} aria-expanded={expanded}>
              {expanded ? "Shorter caption" : "Full caption"}
            </button>
          )}
          {ground && !failed && (
            <button type="button" className="answer-figure__more answer-figure__ground" onClick={switchGround} aria-label={`${ground === "dark" ? "Light" : "Dark"} version of ${figure.label}`}>
              {ground === "dark" ? "Light version" : "Dark version"}
            </button>
          )}
        </p>
      </figcaption>
    </figure>
  );
}
