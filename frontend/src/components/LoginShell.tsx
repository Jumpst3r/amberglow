import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import ThemeToggle from "./ThemeToggle";
import "./LoginPage.css";
import BrandMark from "./BrandMark";
import { hosted } from "../ext";
import { legalLinks } from "../legalLinks";

interface Props {
  children?: ReactNode;
  /** Replaces the sign-in page's footer links. `null` leaves the footer out. */
  footer?: ReactNode | null;
  /** The brand is a mark, not a link home: for screens with nowhere to go. */
  staticBrand?: boolean;
}

/**
 * The page frame shared by every screen on the way into the app: sign-in,
 * the wait for approval, and the moment of arrival. The brand and a card sit
 * over a blurred picture of the library, so each of them previews where the
 * reader is headed and they read as one place rather than three pages. The
 * picture is decoration only, hidden from assistive tech, and the stylesheet
 * picks the light or dark capture, desktop or phone, to match.
 */
export default function LoginShell({ children, footer, staticBrand = false }: Props) {
  const brand = (
    <>
      <BrandMark className="logo__glyph login-brand__glyph" />
      <span className="login-brand__name" aria-hidden="true">amberglow</span>
    </>
  );
  return (
    <main className="main login-page">
      <div className="login-page__backdrop" aria-hidden="true" />
      {staticBrand ? (
        <div className="login-brand" role="img" aria-label="Amberglow">{brand}</div>
      ) : (
        <Link to="/" className="login-brand" aria-label="Amberglow home">{brand}</Link>
      )}
      {children}
      {footer !== null && (
        <footer className="login-footer">
          {footer ?? (
            <>
              {hosted.Landing && (
                <>
                  <Link to="/">About</Link>
                  <span aria-hidden="true">·</span>
                </>
              )}
              {legalLinks.terms && (
                <>
                  <Link to={legalLinks.terms}>Terms</Link>
                  <span aria-hidden="true">·</span>
                </>
              )}
              {legalLinks.privacy && (
                <>
                  <Link to={legalLinks.privacy}>Privacy</Link>
                  <span aria-hidden="true">·</span>
                </>
              )}
              {/* Readable signed out only where there is a public site;
                  otherwise it is in the account menu after signing in. */}
              {hosted.SiteBar && (
                <>
                  <Link to="/licenses">Licenses</Link>
                  <span aria-hidden="true">·</span>
                </>
              )}
              <ThemeToggle />
            </>
          )}
        </footer>
      )}
    </main>
  );
}
