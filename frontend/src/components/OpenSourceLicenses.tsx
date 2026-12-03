import { useEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import BackToLibrary from "./BackToLibrary";
import { hosted } from "../ext";
import { centerInStrip, goToSection, useActiveSection, useDarkTheme } from "./about/landingNav";
// The public pages share one stylesheet for their bar, footer and type; the
// notices use the legal-page layout (PrivacyPolicy.css) and add the package list.
import "./About.css";
import "./PrivacyPolicy.css";
import "./OpenSourceLicenses.css";

/** One package, as vite-plugin-licenses.ts writes it at build time. */
interface Entry {
  name: string;
  version: string;
  license: string;
  homepage?: string;
  text?: string;
}

const NOTICES_JSON = "/third-party-licenses.json";
const NOTICES_TXT = "/third-party-licenses.txt";

const SECTIONS = [
  { id: "about", label: "About these notices" },
  { id: "summary", label: "Licenses at a glance" },
  { id: "packages", label: "Packages" },
  { id: "other", label: "Other software" },
] as const;
type SectionId = (typeof SECTIONS)[number]["id"];
const SECTION_IDS = SECTIONS.map((sec) => sec.id);
const NUM = Object.fromEntries(SECTIONS.map((sec, i) => [sec.id, i + 1])) as Record<SectionId, number>;

function Ref({ id }: { id: SectionId }) {
  return <span className="lp-ref" aria-hidden="true">{NUM[id]}</span>;
}

type Load = { state: "loading" } | { state: "error" } | { state: "ready"; entries: Entry[] };

/**
 * The open-source notices: every third-party package the web app ships, with
 * its license text. The list is not kept by hand; the build writes it
 * (vite-plugin-licenses.ts) from what actually lands in the bundle, so it is
 * only present in a production build. Public, and drawn like the other public
 * pages: the public site's chrome when signed out, the bare page in the app.
 */
export default function OpenSourceLicenses({ isLoggedIn = false, embedded = false }: {
  isLoggedIn?: boolean;
  /** Rendered inside the in-app window (signed in, desktop): the document
   *  alone, without the public site's bar, footer and way back. */
  embedded?: boolean;
}) {
  // The app already has its <main>; inside the window this is a region of it.
  const Main = embedded ? "div" : "main";
  const dark = useDarkTheme();
  const active = useActiveSection(SECTION_IDS);
  const toc = useRef<HTMLOListElement>(null);
  useEffect(() => {
    const strip = toc.current;
    centerInStrip(strip, active ? strip?.querySelector<HTMLElement>(`a[href="#${active}"]`) ?? null : null);
  }, [active]);

  const [load, setLoad] = useState<Load>({ state: "loading" });
  useEffect(() => {
    let live = true;
    fetch(NOTICES_JSON)
      .then((r) => (r.ok ? r.json() : Promise.reject(new Error(String(r.status)))))
      .then((entries: Entry[]) => { if (live) setLoad({ state: "ready", entries }); })
      .catch(() => { if (live) setLoad({ state: "error" }); });
    return () => { live = false; };
  }, []);

  const [query, setQuery] = useState("");
  const entries = useMemo(() => (load.state === "ready" ? load.entries : []), [load]);
  const shown = useMemo(() => {
    const q = query.trim().toLowerCase();
    return q ? entries.filter((e) => e.name.toLowerCase().includes(q) || e.license.toLowerCase().includes(q)) : entries;
  }, [entries, query]);
  const tally = useMemo(() => {
    const counts = new Map<string, number>();
    for (const e of entries) counts.set(e.license, (counts.get(e.license) ?? 0) + 1);
    return [...counts].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
  }, [entries]);

  return (
    <div className={`lp pp oss${embedded ? " pp--embedded" : isLoggedIn ? " pp--app page-enter" : " page-enter"}`}>
      {!isLoggedIn && !embedded && hosted.SiteBar && (
        <>
          <a className="lp-skip" href="#main">Skip to content</a>
          <hosted.SiteBar dark={dark} />
        </>
      )}

      <Main id={embedded ? undefined : "main"} className="lp-wrap">
        {isLoggedIn && !embedded && <BackToLibrary />}
        <header className="pp-head">
          {!embedded && <h1>Open-source licenses</h1>}
          <p className="pp-head__sub">
            {load.state === "ready"
              ? `${entries.length} packages · generated with this release`
              : "Generated with each release"}
          </p>
        </header>

        <div className="pp-grid">
          <nav className="pp-toc" aria-label="Sections">
            <p className="pp-toc__label" aria-hidden="true">Contents</p>
            <ol ref={toc}>
              {SECTIONS.map((sec) => (
                <li key={sec.id}>
                  <a
                    href={`#${sec.id}`}
                    aria-current={active === sec.id ? "true" : undefined}
                    onClick={(e) => goToSection(e, sec.id)}
                  >
                    <span className="pp-toc__n" aria-hidden="true">{NUM[sec.id]}</span>
                    {sec.label}
                  </a>
                </li>
              ))}
            </ol>
          </nav>

          <div className="pp-body">
            <aside className="privacy-tldr" aria-label="Summary">
              <p className="privacy-tldr__label">The short version</p>
              <p>
                Amberglow is built on open-source software, and we are grateful
                to the people who write it. This page lists every third-party
                package the web app sends to your browser, with the license it is
                used under and the full license text.
              </p>
            </aside>

            <article className="privacy-prose">
              <section id="about">
                <h2><Ref id="about" />About these notices</h2>
                <p>
                  The list is produced automatically each time the app is built,
                  from the code that actually ends up in it, so it always matches
                  the version you are using. Each entry keeps the copyright notice
                  and license text its authors ship with the package.
                </p>
                <p>
                  Where a package is offered under a choice of licenses, we use it
                  under the one shown here: <code>citeproc</code> under the Common
                  Public Attribution License 1.0, <code>elkjs</code> under the
                  Eclipse Public License 2.0, and <code>dompurify</code> under the
                  Apache License 2.0. We use these packages unmodified.
                </p>
                <p>
                  The same notices are available as{" "}
                  <a className="privacy-inline-link" href={NOTICES_TXT}>a plain text file</a>.
                </p>
              </section>

              <section id="summary">
                <h2><Ref id="summary" />Licenses at a glance</h2>
                {load.state === "ready" ? (
                  <ul className="oss-tally">
                    {tally.map(([license, n]) => (
                      <li key={license}>
                        <button
                          type="button"
                          className="oss-tally__item"
                          aria-pressed={query === license}
                          onClick={() => {
                            setQuery(query === license ? "" : license);
                            document.getElementById("packages")?.scrollIntoView({ behavior: "smooth", block: "start" });
                          }}
                        >
                          <span className="oss-tally__license">{license}</span>
                          <span className="oss-tally__n">{n}</span>
                        </button>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <Status load={load} />
                )}
              </section>

              <section id="packages">
                <h2><Ref id="packages" />Packages</h2>
                {load.state === "ready" ? (
                  <>
                    <div className="oss-filter">
                      <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                        <circle cx="11" cy="11" r="7" />
                        <line x1="21" y1="21" x2="16.65" y2="16.65" />
                      </svg>
                      <input
                        type="search"
                        value={query}
                        onChange={(e) => setQuery(e.target.value)}
                        placeholder="Filter by package or license"
                        aria-label="Filter packages"
                      />
                      <span className="oss-filter__count" aria-live="polite">
                        {shown.length === entries.length ? `${entries.length}` : `${shown.length} of ${entries.length}`}
                      </span>
                    </div>
                    <ul className="oss-list">
                      {shown.map((e) => (
                        <li key={`${e.name}@${e.version}`}>
                          <details className="oss-pkg">
                            <summary>
                              <span className="oss-pkg__name">{e.name}</span>
                              <span className="oss-pkg__license">{e.license}</span>
                              <svg className="oss-pkg__chev" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                                <polyline points="6 9 12 15 18 9" />
                              </svg>
                            </summary>
                            <div className="oss-pkg__body">
                              {e.homepage && (
                                <a className="privacy-inline-link" href={e.homepage} target="_blank" rel="noopener noreferrer">
                                  {e.homepage.replace(/^https?:\/\//, "")}
                                </a>
                              )}
                              <pre>{e.text ?? `This package ships no license file. It is published under ${e.license}.`}</pre>
                            </div>
                          </details>
                        </li>
                      ))}
                    </ul>
                    {shown.length === 0 && <p>No package matches “{query}”.</p>}
                  </>
                ) : (
                  <Status load={load} />
                )}
              </section>

              <section id="other">
                <h2><Ref id="other" />Other software</h2>
                <p>
                  The typefaces DM Sans, Source Serif 4, JetBrains Mono and
                  Atkinson Hyperlegible are used under the SIL Open Font License
                  1.1; their notices are listed above with their packages.
                </p>
                <p>
                  The servers that run Amberglow also use open-source software.
                  That software is not distributed to you, but we thank its
                  authors all the same. The Word add-in loads Microsoft’s Office
                  JavaScript API from Microsoft, under Microsoft’s own terms.
                </p>
              </section>
            </article>

            {isLoggedIn && !embedded && (
              <div className="privacy-back">
                <Link to="/" className="privacy-back-link">
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <line x1="19" y1="12" x2="5" y2="12" />
                    <polyline points="12 19 5 12 12 5" />
                  </svg>
                  Back to home
                </Link>
              </div>
            )}
          </div>
        </div>
      </Main>

      {!isLoggedIn && !embedded && hosted.SiteFooter && <hosted.SiteFooter />}
    </div>
  );
}

function Status({ load }: { load: Load }) {
  if (load.state === "loading") return <p className="oss-status">Loading the list…</p>;
  return (
    <p className="oss-status">
      The list could not be loaded. It is written by the production build, so a
      development server does not have it.
    </p>
  );
}
