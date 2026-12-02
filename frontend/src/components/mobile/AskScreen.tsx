import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import EmptyLibraryStart from "../EmptyLibraryStart";
import { getCollectionColor } from "../../lib/collectionColors";
import { collectionLabel } from "../../lib/collectionTree";
import { pendingConversationState } from "../../lib/askNavigation";
import {
  chatScopeLabel, docTitle, isScopeEmpty, isSharedKey, scopeDocCount, shortDocTitle, suggestScope,
  toggleCollection, toggleDoc,
  type ChatScope, type ScopeSources, type SelectablePickerItem,
} from "../../lib/chatScope";
import { timeAgo } from "../../lib/timeAgo";
import WorkspaceBootstrap from "../WorkspaceBootstrap";
import SpinningMark from "../SpinningMark";
import QuestionCandidates from "../QuestionCandidates";
import AskScopeSheet from "./AskScopeSheet";
import { IconClose, IconDoc, IconFolder, IconLibrary, IconPeople, IconPlus } from "../chat/scopeIcons";
import { warmSearch } from "../../lib/warmSearch";

/**
 * Asking a question, on a phone.
 *
 * The desktop page is a hero: a title centred in the window with a composer
 * under it. On a phone that shape puts the one control that matters in the
 * middle of the screen, and then the keyboard opens and covers it. So the
 * phone gets the shape every messaging app on the device already uses: the
 * composer is docked to the bottom, above the tab bar and above the keyboard,
 * and the space above it belongs to what you might want to ask.
 *
 * The composer is one card holding the three things the desktop composer
 * holds — what is being asked about, the question, and how to answer it:
 *
 *   • picked collections and papers ride along the top as removable chips,
 *     and the sources button in the foot says how many papers that is and
 *     opens the picker sheet (search, the collection tree, papers);
 *   • typing "@" at the start of a word opens the same sheet, already
 *     searching, as the desktop's inline mention does;
 *   • while a question is typed, collections and papers it seems to be about
 *     are offered above the card, one tap each ("Focus on");
 *   • Extended thinking is a labelled switch, and flipping it says what it
 *     does — a tooltip is not something a finger can open.
 *
 * Above the dock: a short header, the library's own candidate questions, and
 * the last few conversations. Navigation the tab bar already carries (back
 * to the library) is not repeated here.
 */

interface Props {
  hasDocuments: boolean;
  sources: ScopeSources;
  scope: ChatScope;
  onScopeChange: (scope: ChatScope) => void;
  /** Questions drawn from the library, offered as one-tap starts. */
  suggestions: string[];
  /** The conversations, newest first. */
  recent: { id: string; query: string; created_at?: string; error?: string }[];
  profileIncomplete?: boolean;
}

type ChipKind = "collection" | "shared" | "doc";
interface Chip { kind: ChipKind; key: string; label: string; title: string; color?: string }

const RECENT_SHOWN = 3;

export default function AskScreen({
  hasDocuments, sources, scope, onScopeChange, suggestions, recent, profileIncomplete = false,
}: Props) {
  const [query, setQuery] = useState("");
  // Self-critique is off: it holds the whole answer back until a draft,
  // a review and often a rewrite have finished (~30s before any text), where
  // the plain path streams the answer as it is written.
  const selfCritique = false;
  /** The sheet is open; "mention" when "@" opened it, keyboard already up. */
  const [scopeOpen, setScopeOpen] = useState<null | "button" | "mention">(null);
  const [announce, setAnnounce] = useState("");
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const navigate = useNavigate();
  const location = useLocation();

  const empty = isScopeEmpty(scope);
  const docCount = scopeDocCount(scope, sources);
  const hasSources = sources.collections.length > 0 || sources.shared.length > 0 || sources.docs.length > 0;

  // A "first question" deep link (?q=…) lands here ready to send.
  useEffect(() => {
    const params = new URLSearchParams(location.search);
    const prefill = params.get("q");
    if (!prefill) return;
    setQuery(prefill);
    params.delete("q");
    const cleaned = params.toString();
    navigate({ pathname: location.pathname, search: cleaned ? `?${cleaned}` : "" }, { replace: true });
    // Once, on arrival.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);


  // The field grows with what is typed, to a few lines, then scrolls.
  useEffect(() => {
    const el = inputRef.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
  }, [query]);

  const allNames = useMemo(() => [...sources.collections, ...sources.shared.map((s) => s.label)], [sources]);
  const chips: Chip[] = useMemo(() => [
    ...scope.collections.map((key): Chip => {
      if (isSharedKey(key)) {
        const s = sources.shared.find((x) => x.key === key);
        return { kind: "shared", key, label: s?.label ?? "Shared collection", title: s ? `${s.label}, shared by ${s.owner}` : "Shared collection" };
      }
      return {
        kind: "collection", key, label: collectionLabel(key),
        title: key.replace(/\//g, " › "), color: getCollectionColor(key, allNames).solid,
      };
    }),
    ...scope.docIds.map((id): Chip => {
      const doc = sources.docs.find((d) => d.id === id);
      return { kind: "doc", key: id, label: doc ? shortDocTitle(doc) : "Paper", title: doc ? docTitle(doc) : "Paper" };
    }),
  ], [scope, sources, allNames]);

  const focusSuggestions = useMemo(
    () => (query.trim().length >= 4 && !scopeOpen ? suggestScope(query, sources, scope) : []),
    [query, sources, scope, scopeOpen],
  );

  const apply = (kind: ChipKind, key: string, label?: string) => {
    const removing = kind === "doc" ? scope.docIds.includes(key) : scope.collections.includes(key);
    onScopeChange(kind === "doc" ? toggleDoc(scope, key) : toggleCollection(scope, key, sources.docs));
    if (label) setAnnounce(`${removing ? "Removed" : "Added"} ${label}`);
  };

  const onPick = (item: SelectablePickerItem) => apply(item.kind, item.key, item.label);

  const clearScope = () => {
    onScopeChange({ collections: [], docIds: [] });
    setAnnounce("Asking about all papers");
  };

  const ask = (text: string) => {
    const trimmed = text.trim();
    if (!hasDocuments || !trimmed) return;
    navigate("/conversation/pending", {
      state: pendingConversationState(
        trimmed, scope.collections, selfCritique, scope.docIds,
        chatScopeLabel(scope, sources),
      ),
    });
  };

  const onSubmit = (e: FormEvent) => { e.preventDefault(); ask(query); };

  const onChange = (e: React.ChangeEvent<HTMLTextAreaElement>) => {
    warmSearch();
    const el = e.target;
    const next = el.value;
    const caret = el.selectionStart;
    // "@" typed at the start of a word opens the picker, as the desktop's
    // inline mention does. The "@" itself is not kept: the pick becomes a
    // chip, and the question holds only what the reader wrote.
    const typedOne = next.length === query.length + 1;
    if (typedOne && hasSources && next[caret - 1] === "@" && (caret === 1 || /\s/.test(next[caret - 2]))) {
      setQuery(next.slice(0, caret - 1) + next.slice(caret));
      setScopeOpen("mention");
      return;
    }
    setQuery(next);
  };

  const closeSheet = () => {
    const fromMention = scopeOpen === "mention";
    setScopeOpen(null);
    if (fromMention) requestAnimationFrame(() => inputRef.current?.focus());
  };

  const sourcesLabel = empty ? "All papers" : `${docCount.toLocaleString()} ${docCount === 1 ? "paper" : "papers"}`;
  const placeholder = !hasDocuments
    ? "Upload a paper to start asking"
    : empty
      ? "Ask about your papers…"
      : `Ask about ${docCount === 1 ? "this paper" : `these ${docCount} papers`}…`;
  const shownRecent = recent.slice(0, RECENT_SHOWN);

  return (
    <main className="ask-screen">
      <div className="ask-screen__scroll">
        <header className="ask-screen__head">
          <SpinningMark className="ask-screen__mark" />
          <h1 className="ask-screen__title">Ask your library</h1>
          <p className="ask-screen__sub">
            {hasDocuments
              ? "Every answer cites the paper and page it came from."
              : "Answers are drawn from your own papers, with the page they came from."}
          </p>
        </header>

        {!hasDocuments && <EmptyLibraryStart placement="mobile" />}

        {hasDocuments && (
          <QuestionCandidates
            questions={suggestions}
            onSelect={ask}
            placement="mobile"
            activeCollections={scope.collections}
            docIds={scope.docIds}
            max={3}
          />
        )}

        {shownRecent.length > 0 && (
          <section className="ask-recent" aria-labelledby="ask-recent-label">
            <div className="ask-section-head">
              <h2 id="ask-recent-label" className="ask-section-head__label">Recent</h2>
              {recent.length > RECENT_SHOWN && (
                <button type="button" className="ask-section-head__more" onClick={() => window.dispatchEvent(new Event("mobilemenu:chats"))}>
                  See all {recent.length}
                </button>
              )}
            </div>
            <ul className="ask-recent__list">
              {shownRecent.map((c) => (
                <li key={c.id}>
                  <button type="button" className="ask-recent__item" onClick={() => navigate(`/conversation/${c.id}`)}>
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
                    </svg>
                    <span className="ask-recent__text">{c.query || "Untitled"}</span>
                    {c.created_at && <span className="ask-recent__time">{timeAgo(c.created_at)}</span>}
                  </button>
                </li>
              ))}
            </ul>
          </section>
        )}

        {/* With no papers the prompt above is the getting-started panel; a
            second one under it only repeated it. */}
        {hasDocuments && (
          <WorkspaceBootstrap placement="mobile" conversationCount={recent.length} profileIncomplete={profileIncomplete} />
        )}
      </div>

      <div className="ask-dock">

        {focusSuggestions.length > 0 && (
          <div className="ask-focus" role="group" aria-label="Suggested sources">
            <span className="ask-focus__label">Focus on</span>
            {focusSuggestions.map((s) => (
              <button key={`${s.kind}:${s.key}`} type="button" className="ask-focus__chip" onClick={() => apply(s.kind, s.key, s.label)}>
                {s.kind === "collection" ? <IconFolder /> : <IconDoc />}
                <span>{s.label}</span>
                <IconPlus />
              </button>
            ))}
          </div>
        )}

        <form className={`ask-composer${!hasDocuments ? " ask-composer--disabled" : ""}`} onSubmit={onSubmit}>
          {chips.length > 0 && (
            <ul className="ask-composer__chips" aria-label="Asking about">
              {chips.map((chip) => (
                <li key={`${chip.kind}:${chip.key}`} className={`ask-tag ask-tag--${chip.kind}`} title={chip.title}>
                  <span className="ask-tag__icon" style={chip.color ? { color: chip.color } : undefined}>
                    {chip.kind === "collection" ? <IconFolder /> : chip.kind === "shared" ? <IconPeople /> : <IconDoc />}
                  </span>
                  <span className="ask-tag__label">{chip.label}</span>
                  <button
                    type="button"
                    className="ask-tag__remove"
                    aria-label={`Remove ${chip.label}`}
                    onClick={() => apply(chip.kind, chip.key, chip.label)}
                  >
                    <IconClose />
                  </button>
                </li>
              ))}
              {chips.length >= 2 && (
                <li>
                  <button type="button" className="ask-tag-clear" onClick={clearScope}>Clear</button>
                </li>
              )}
            </ul>
          )}

          <textarea
            ref={inputRef}
            className="ask-composer__input"
            rows={1}
            value={query}
            onChange={onChange}
            onFocus={warmSearch}
            onKeyDown={(e) => {
              // A hardware keyboard's Enter sends; Shift+Enter is a newline.
              if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); ask(query); }
            }}
            placeholder={placeholder}
            aria-label="Your question"
            disabled={!hasDocuments}
            enterKeyHint="send"
          />

          <div className="ask-composer__foot">
            <button
              type="button"
              className={`ask-sources${empty ? "" : " ask-sources--scoped"}`}
              onClick={() => setScopeOpen("button")}
              aria-haspopup="dialog"
              aria-expanded={!!scopeOpen}
              disabled={!hasDocuments || !hasSources}
              aria-label={`Ask about: ${sourcesLabel}. Change`}
            >
              {empty ? <IconLibrary /> : <IconFolder />}
              <span className="ask-sources__label">{sourcesLabel}</span>
              {empty && <span className="ask-sources__count">{sources.docs.length}</span>}
              <svg className="ask-sources__caret" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9" /></svg>
            </button>

            <button
              type="submit"
              className="ask-composer__send"
              aria-label="Ask"
              disabled={!hasDocuments || !query.trim()}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.25" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <line x1="12" y1="19" x2="12" y2="5" /><polyline points="5 12 12 5 19 12" />
              </svg>
            </button>
          </div>
        </form>
        <span className="sr-only" aria-live="polite">{announce}</span>
      </div>

      {scopeOpen && (
        <AskScopeSheet
          scope={scope}
          sources={sources}
          onToggle={onPick}
          onClear={clearScope}
          onClose={closeSheet}
          autoFocusSearch={scopeOpen === "mention"}
        />
      )}
    </main>
  );
}
