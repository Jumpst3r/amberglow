import { useContext, useState } from "react";
import RichText from "../RichText";
import { FigureImageContext } from "../../lib/figures";
import { knownGround, readGround, rememberRead } from "../../lib/figureGround";
import { aboutName } from "../../lib/askAbout";
import type { AskAbout } from "../../types/conversation";

/**
 * What a question is about, when the reader pointed at it: a figure or
 * table with its paper, or a passage of an answer. The same card sits in the
 * composer while the question is written, where it can be taken away, and
 * with the question once it is asked.
 */
export default function AboutCard({ about, onRemove }: { about: AskAbout; onRemove?: () => void }) {
  return (
    <div className={`about-card${about.figure ? "" : " about-card--passage"}`}>
      {about.figure ? (
        <>
          <Thumbnail about={about} />
          <span className="about-card__text">
            <span className="sr-only">About </span>
            <strong>{about.label}</strong>
            {about.paper && <span className="about-card__paper">{about.paper}</span>}
          </span>
        </>
      ) : (
        <span className="about-card__text">
          <span className="sr-only">About this passage: </span>
          <RichText text={(about.text ?? "").replace(/\n+/g, " ")} mode="math" />
        </span>
      )}
      {onRemove && (
        <button type="button" className="about-card__remove" onClick={onRemove} aria-label={`Don't ask about ${aboutName(about)}`} title="Remove">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" />
          </svg>
        </button>
      )}
    </div>
  );
}

/** The figure, small, on the ground it is shown on in the answer. */
function Thumbnail({ about }: { about: AskAbout }) {
  const src = useContext(FigureImageContext)(about.doc_id ?? "", about.figure ?? "");
  const [ground, setGround] = useState(() => knownGround(src));
  const [failed, setFailed] = useState(false);
  if (failed) return null;
  return (
    <span className={`about-card__image about-card__image--${ground ?? "paper"}`}>
      <img
        src={src}
        alt=""
        decoding="async"
        onLoad={(e) => {
          if (!knownGround(src)) rememberRead(src, readGround(e.currentTarget));
          setGround(knownGround(src));
        }}
        onError={() => setFailed(true)}
      />
    </span>
  );
}
