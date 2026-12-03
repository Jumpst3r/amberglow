import { Link } from "react-router-dom";

/** The "Library" link at the top of a signed-in page, styled like the one on the conversation page. */
export default function BackToLibrary() {
  return (
    <Link to="/library" className="conversation-back pp-back-top">
      <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <polyline points="15 18 9 12 15 6" />
      </svg>
      Library
    </Link>
  );
}
