import { useState, type ReactNode } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import type { UserDocument } from "../../types/library";
import { libraryNextStep, NEXT_STEP_DISMISS_KEYS, readNextStepDismissed } from "../../lib/libraryNextStep";
import { firstQuestionSubject, isWebPageQuestion } from "../../lib/firstQuestion";
import { overlayLinkState } from "../../lib/overlayRoutes";
import { useExtension } from "../../hooks/useExtension";
import { useIsPhone } from "../../hooks/useMediaQuery";
import { useJobsOptional } from "../../hooks/JobsContext";

interface Props {
  documents: UserDocument[];
  /** Chats this account has had; null while the list is still unknown. */
  conversationCount: number | null;
  /** Opens the importer on its Zotero tab. */
  onImportZotero: () => void;
}

const svg = {
  viewBox: "0 0 24 24",
  fill: "none",
  stroke: "currentColor",
  strokeWidth: 1.8,
  strokeLinecap: "round" as const,
  strokeLinejoin: "round" as const,
  "aria-hidden": true,
};

const ICONS = {
  ask: <svg {...svg}><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" /></svg>,
  zotero: <svg {...svg}><path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20" /><path d="M6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5v-15A2.5 2.5 0 0 1 6.5 2z" /></svg>,
  extension: <svg {...svg}><rect x="3" y="4" width="18" height="16" rx="2" /><line x1="3" y1="9" x2="21" y2="9" /><line x1="12" y1="12" x2="12" y2="17" /><polyline points="9.5 14.5 12 17 14.5 14.5" /></svg>,
  agent: <svg {...svg}><polyline points="4 17 10 11 4 5" /><line x1="12" y1="19" x2="20" y2="19" /></svg>,
};

function Chevron() {
  return (
    <svg className="lib-next__chevron" {...svg} strokeWidth={2}>
      <polyline points="9 18 15 12 9 6" />
    </svg>
  );
}

function Row({ icon, title, hint, onClick, primary }: {
  icon: ReactNode; title: ReactNode; hint: string; onClick: () => void; primary?: boolean;
}) {
  return (
    <li>
      <button type="button" className={`lib-next__row${primary ? " lib-next__row--primary" : ""}`} onClick={onClick}>
        <span className="lib-next__icon">{icon}</span>
        <span className="lib-next__copy">
          <span className="lib-next__title">{title}</span>
          <span className="lib-next__hint">{hint}</span>
        </span>
        {primary ? <span className="lib-next__go">Ask<Chevron /></span> : <Chevron />}
      </button>
    </li>
  );
}

/**
 * The library's suggestion for what to do next, under the list of papers
 * (see lib/libraryNextStep). One quiet panel in the list's own language —
 * rows with a hover, not floating cards — so it reads as part of the
 * library rather than as an advert laid under it.
 */
export default function LibraryNextStep({ documents, conversationCount, onImportZotero }: Props) {
  const navigate = useNavigate();
  const location = useLocation();
  const { detected: extensionDetected } = useExtension();
  const isPhone = useIsPhone();
  const [dismissed, setDismissed] = useState(readNextStepDismissed);

  const jobs = useJobsOptional();
  const importing = (jobs?.placeholderCards.length ?? 0) > 0 || (jobs?.activeJobs.length ?? 0) > 0;

  const step = libraryNextStep({ documents, conversationCount, dismissed, importing });
  if (!step) return null;

  const one = documents.length === 1;

  if (step.kind === "preparing") {
    // More on their way than the one listed so far.
    const alone = one && (jobs?.placeholderCards.length ?? 0) === 0;
    return (
      <section className="lib-next" aria-label={alone ? "Preparing your paper" : "Preparing your papers"}>
        <div className="lib-next__panel">
          <header className="lib-next__head">
            <div className="lib-next__heading">
              <h2 className="lib-next__label">{alone ? "Getting your paper ready" : "Getting your papers ready"}</h2>
            </div>
          </header>
          <p className="lib-next__preparing" role="status">
            <span className="lib-next__spinner" aria-hidden="true" />
            A suggested question will appear here.
          </p>
        </div>
      </section>
    );
  }

  const kind = step.kind;
  const dismiss = () => {
    setDismissed((d) => ({ ...d, [kind]: true }));
    try { localStorage.setItem(NEXT_STEP_DISMISS_KEYS[kind], "1"); } catch { /* storage blocked: hidden for this visit */ }
  };

  const openSettings = (to: string) => navigate(to, { state: overlayLinkState(location) });

  const panel = (label: string, title: string, sub: string, rows: ReactNode) => (
    <section className="lib-next" aria-label={label}>
      <div className="lib-next__panel">
        <header className="lib-next__head">
          <div className="lib-next__heading">
            <h2 className="lib-next__label">{title}</h2>
            {sub && <p className="lib-next__sub">{sub}</p>}
          </div>
          <button type="button" className="lib-next__dismiss" onClick={dismiss} aria-label="Dismiss suggestion" title="Not now">
            <svg {...svg} strokeWidth={2}><line x1="18" y1="6" x2="6" y2="18" /><line x1="6" y1="6" x2="18" y2="18" /></svg>
          </button>
        </header>
        <ul className="lib-next__rows">{rows}</ul>
      </div>
    </section>
  );

  if (step.kind === "ask") {
    // A question about one paper names it on a line of its own, rather than
    // quoting a shortened title in a clamped row.
    const { query, docTitle, scopeLabel } = step.question;
    const quoted = docTitle ? `"${docTitle}"` : "";
    const shown = quoted && query.includes(quoted) ? query.replace(quoted, firstQuestionSubject(documents.length, isWebPageQuestion(query))) : query;
    const about = shown !== query ? `About “${docTitle}”` : scopeLabel ? `Across ${scopeLabel}` : "A suggested first question";
    return panel(
      "Ask your first question",
      one ? "Your paper is ready" : "Your papers are ready",
      "",
      <Row
        primary
        icon={ICONS.ask}
        title={shown}
        hint={about}
        onClick={() => navigate("/conversation/pending", { state: step.question })}
      />,
    );
  }

  // Phones take no extensions and run no MCP clients: Zotero is the one way
  // in left to offer there.
  const second = isPhone
    ? null
    : !extensionDetected
      ? { icon: ICONS.extension, title: "Add the browser extension", hint: "Save papers from any page.", to: "/settings/extension" }
      : { icon: ICONS.agent, title: "Connect your agent", hint: "Search your library from Claude.", to: "/settings/mcp" };

  return panel(
    "Add more papers",
    "Add more papers",
    "",
    <>
      <Row icon={ICONS.zotero} title="Import from Zotero" hint="Collections and PDFs." onClick={onImportZotero} />
      {second && <Row icon={second.icon} title={second.title} hint={second.hint} onClick={() => openSettings(second.to)} />}
    </>,
  );
}
