import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import EmptyLibraryStart from "../EmptyLibraryStart";
import ScopePicker, { type ScopePickerHandle } from "./ScopePicker";
import {
  docTitle,
  shortDocTitle,
  isScopeEmpty,
  chatScopeLabel,
  isSharedKey,
  scopeDocCount,
  suggestScope,
  toggleCollection,
  toggleDoc,
  type ChatScope,
  type ScopeSources,
  type SelectablePickerItem,
} from "../../lib/chatScope";
import { collectionLabel } from "../../lib/collectionTree";
import { getCollectionColor } from "../../lib/collectionColors";
import { pendingConversationState } from "../../lib/askNavigation";
import { warmSearch } from "../../lib/warmSearch";
import { IconClose, IconDoc, IconFolder, IconLibrary, IconPeople, IconPlus } from "./scopeIcons";
import { useAICredits } from "../../hooks/useAICredits";
import { creditsBlockAnswers } from "../../lib/aiCredits";
import AICreditsBlockedNote from "../AICreditsBlockedNote";

interface Props {
  sources: ScopeSources;
  scope: ChatScope;
  onScopeChange: (scope: ChatScope) => void;
  hasDocuments: boolean;
}

type ChipKind = "collection" | "shared" | "doc";
interface Chip {
  kind: ChipKind;
  key: string;
  label: string;
  title: string;
  color?: string;
}

const chipId = (kind: ChipKind, key: string) => `${kind === "doc" ? "doc" : "col"}:${key}`;

/** `@word` immediately before the caret, if one is being typed. */
function mentionAt(text: string, caret: number): { start: number; query: string } | null {
  const m = /(^|\s)@([^\s@]{0,40})$/.exec(text.slice(0, caret));
  return m ? { start: caret - m[2].length - 1, query: m[2] } : null;
}

const isMac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);

/**
 * Starting a conversation: one card that holds what is being asked about, the
 * question, and how to answer it.
 *
 * What is being asked about is a token field along the top of the card, like
 * the "To:" line of a mail: chips for what is picked, then a search field that
 * is always there. Focusing it opens the picker; typing fuzzy-searches
 * collections and papers; Enter adds the highlighted one and keeps the list
 * open for the next. The whole flow works from the keyboard:
 *
 *   ⌘K / Ctrl+K   jump to the scope field from anywhere on the page
 *   ↑ ↓ ↵         move through results and add or remove one
 *   ← / ⌫         step onto the chips; ⌫ again removes one
 *   Tab / Esc     on to the question
 *   @             pick inline while writing the question
 */
export default function ChatComposer({ sources, scope, onScopeChange, hasDocuments }: Props) {
  const [query, setQuery] = useState("");
  const [scopeQuery, setScopeQuery] = useState("");
  // Self-critique is off: it holds the whole answer back until a draft,
  // a review and often a rewrite have finished (~30s before any text), where
  // the plain path streams the answer as it is written.
  const selfCritique = false;
  const [picker, setPicker] = useState<null | "scope" | "mention">(null);
  const [mention, setMention] = useState<{ start: number; query: string } | null>(null);
  const [activeOption, setActiveOption] = useState<string | undefined>();
  /** The chip the keyboard is on, while stepping through them from the field. */
  const [activeChip, setActiveChip] = useState<string | null>(null);
  const [announce, setAnnounce] = useState("");
  /** Order things were picked in, so chips read left to right as added. */
  const [order, setOrder] = useState<string[]>([]);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const scopeInputRef = useRef<HTMLInputElement>(null);
  const pickerRef = useRef<ScopePickerHandle>(null);
  const wrapRef = useRef<HTMLDivElement>(null);
  const navigate = useNavigate();
  const location = useLocation();
  const listboxId = "chat-scope-listbox";

  // Without credits for an answer, asking is closed rather than left to fail
  // after the question is sent. Picking sources and typing stay open.
  const { credits } = useAICredits();
  const outOfCredits = creditsBlockAnswers(credits);
  const disabled = !hasDocuments;
  const docCount = scopeDocCount(scope, sources);

  // ?q= prefill, for "first question" deep links.
  useEffect(() => {
    const params = new URLSearchParams(location.search);
    const prefill = params.get("q");
    if (!prefill) return;
    setQuery(prefill);
    params.delete("q");
    const rest = params.toString();
    navigate({ pathname: location.pathname, search: rest ? `?${rest}` : "" }, { replace: true });
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // "/" focuses the question and ⌘K the scope field, from anywhere on the page.
  useEffect(() => {
    if (disabled) return;
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        scopeInputRef.current?.focus();
        return;
      }
      const tag = document.activeElement?.tagName;
      if (e.key === "/" && !e.ctrlKey && !e.metaKey && tag !== "INPUT" && tag !== "TEXTAREA") {
        e.preventDefault();
        textareaRef.current?.focus();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [disabled]);

  // The field grows with the question, up to a few lines.
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 200)}px`;
  }, [query]);

  // A click outside the card closes the picker.
  useEffect(() => {
    if (!picker) return;
    const onDown = (e: MouseEvent) => {
      if (!wrapRef.current?.contains(e.target as Node)) closePicker();
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [picker]);

  function closePicker() {
    setPicker(null);
    setMention(null);
    setActiveOption(undefined);
  }

  const suggestions = useMemo(
    () => (query.trim().length >= 4 && !picker ? suggestScope(query, sources, scope) : []),
    [query, sources, scope, picker],
  );

  // ── Chips ──
  const allNames = useMemo(() => [...sources.collections, ...sources.shared.map((s) => s.label)], [sources]);
  const chips: Chip[] = useMemo(() => {
    const list: Chip[] = [
      ...scope.collections.map((key): Chip => {
        if (isSharedKey(key)) {
          const s = sources.shared.find((x) => x.key === key);
          return { kind: "shared", key, label: s?.label ?? "Shared collection", title: s ? `${s.label}, shared by ${s.owner}` : "Shared collection" };
        }
        return {
          kind: "collection",
          key,
          label: collectionLabel(key),
          title: `${key.replace(/\//g, " › ")}, including everything inside`,
          color: getCollectionColor(key, allNames).solid,
        };
      }),
      ...scope.docIds.map((id): Chip => {
        const doc = sources.docs.find((d) => d.id === id);
        // A chip goes by the paper's short name ("ColBERT"); the full title
        // is in the tooltip and in the picker.
        return { kind: "doc", key: id, label: doc ? shortDocTitle(doc) : "Paper", title: doc ? docTitle(doc) : "Paper" };
      }),
    ];
    // Picked here: in the order picked. Anything that arrived with the page
    // (the library's "Ask about these") keeps its place ahead of them.
    const rank = (c: Chip) => order.indexOf(chipId(c.kind, c.key));
    return list
      .map((c, i) => ({ c, i }))
      .sort((a, b) => rank(a.c) - rank(b.c) || a.i - b.i)
      .map(({ c }) => c);
  }, [scope, sources, allNames, order]);

  const apply = (kind: ChipKind, key: string) => {
    const id = chipId(kind, key);
    const removing = kind === "doc" ? scope.docIds.includes(key) : scope.collections.includes(key);
    setOrder((cur) => (removing ? cur.filter((x) => x !== id) : [...cur.filter((x) => x !== id), id]));
    onScopeChange(kind === "doc" ? toggleDoc(scope, key) : toggleCollection(scope, key, sources.docs));
    const label = chips.find((c) => c.kind === kind && c.key === key)?.label
      ?? (kind === "doc" ? sources.docs.find((d) => d.id === key)?.description : collectionLabel(key));
    setAnnounce(`${removing ? "Removed" : "Added"} ${label ?? ""}`);
  };

  const clearScope = () => {
    onScopeChange({ collections: [], docIds: [] });
    setOrder([]);
    setActiveChip(null);
    setAnnounce("Cleared. Asking about all papers");
  };

  const removeChip = (chip: Chip) => {
    const at = chips.indexOf(chip);
    apply(chip.kind, chip.key);
    // Land on the neighbour, so ⌫ ⌫ ⌫ clears right to left.
    const next = chips[at - 1] ?? chips[at + 1];
    setActiveChip(next && next !== chip ? chipId(next.kind, next.key) : null);
  };

  const onPick = (item: SelectablePickerItem) => {
    const picked = item.kind === "doc" ? scope.docIds.includes(item.key) : scope.collections.includes(item.key);
    // Naming something with @ in a question means "include it": it never
    // takes off something already picked.
    if (!(picker === "mention" && picked)) apply(item.kind, item.key);
    if (picker === "scope") {
      // Keep the list and the query: ↓ ↵ adds the next match, and the next
      // keystroke replaces the selected text to start a new search.
      requestAnimationFrame(() => scopeInputRef.current?.select());
      return;
    }
    if (picker === "mention" && mention) {
      // The pick becomes a chip; the "@text" that summoned it is simply
      // removed, so the question holds only what the reader typed.
      const end = mention.start + 1 + mention.query.length;
      let before = query.slice(0, mention.start);
      let after = query.slice(end);
      // Don't leave a double space where the mention was.
      if (before.endsWith(" ") && after.startsWith(" ")) after = after.slice(1);
      if (before.length === 0) after = after.replace(/^\s+/, "");
      if (after.length === 0) before = before.replace(/\s+$/, before.trim() ? " " : "");
      setQuery(before + after);
      closePicker();
      const caret = before.length;
      requestAnimationFrame(() => {
        const el = textareaRef.current;
        if (!el) return;
        el.focus();
        el.setSelectionRange(caret, caret);
      });
    }
  };

  const syncMention = (text: string, caret: number) => {
    const m = mentionAt(text, caret);
    setMention(m);
    if (m) setPicker("mention");
    else if (picker === "mention") closePicker();
  };

  const submit = (e?: FormEvent) => {
    e?.preventDefault();
    const text = query.trim();
    if (disabled || outOfCredits || !text) return;
    navigate("/conversation/pending", {
      state: pendingConversationState(
        text,
        scope.collections,
        selfCritique,
        scope.docIds,
        chatScopeLabel(scope, sources),
      ),
    });
  };

  const focusQuestion = () => {
    closePicker();
    setActiveChip(null);
    textareaRef.current?.focus();
  };

  // ── Scope field keys ──
  const onScopeKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    const el = e.currentTarget;
    const atStart = el.selectionStart === 0 && el.selectionEnd === 0;

    // Tab always moves on to the question: nothing in the row between them
    // takes focus, so a space typed next can't land on a button.
    if (e.key === "Tab" && !e.shiftKey) {
      closePicker();
      setActiveChip(null);
      setScopeQuery("");
      return;
    }

    if (activeChip) {
      const at = chips.findIndex((c) => chipId(c.kind, c.key) === activeChip);
      const chip = chips[at];
      switch (e.key) {
        case "ArrowLeft":
          if (at > 0) setActiveChip(chipId(chips[at - 1].kind, chips[at - 1].key));
          break;
        case "ArrowRight":
          setActiveChip(at < chips.length - 1 ? chipId(chips[at + 1].kind, chips[at + 1].key) : null);
          break;
        case "Backspace":
        case "Delete":
          if (chip) removeChip(chip);
          break;
        case "Escape":
          setActiveChip(null);
          break;
        default:
          setActiveChip(null);
          return;
      }
      e.preventDefault();
      return;
    }

    // ⌘⌫ / Ctrl+⌫ on an empty field clears the lot, the keyboard's "Clear".
    if (e.key === "Backspace" && (e.metaKey || e.ctrlKey) && !scopeQuery && chips.length > 0) {
      e.preventDefault();
      clearScope();
      return;
    }
    if ((e.key === "Backspace" || e.key === "ArrowLeft") && atStart && chips.length > 0) {
      e.preventDefault();
      const last = chips[chips.length - 1];
      setActiveChip(chipId(last.kind, last.key));
      return;
    }
    if (picker === "scope" && pickerRef.current?.handleKey(e)) {
      if (e.key === "Escape") setScopeQuery("");
      return;
    }
    if (e.key === "Escape" || (e.key === "Enter" && !scopeQuery)) {
      e.preventDefault();
      focusQuestion();
      return;
    }
    if (e.key === "ArrowDown" && !picker) {
      e.preventDefault();
      setPicker("scope");
      return;
    }
  };

  // ── Question keys ──
  const onKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (picker === "mention" && pickerRef.current?.handleKey(e)) return;
    if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      submit();
      return;
    }
    // Backspace at the very start steps back onto the chips, as in a mail
    // "To:" field; one more removes the last.
    const el = e.currentTarget;
    if (e.key === "Backspace" && el.selectionStart === 0 && el.selectionEnd === 0 && chips.length > 0) {
      e.preventDefault();
      const last = chips[chips.length - 1];
      scopeInputRef.current?.focus();
      setActiveChip(chipId(last.kind, last.key));
      closePicker();
    }
  };

  const empty = isScopeEmpty(scope);
  const placeholder = disabled
    ? "Upload a paper to start asking questions"
    : empty
      ? "Ask anything about your papers…"
      : `Ask about ${docCount === 1 ? "this paper" : `these ${docCount} papers`}…`;
  const scopePlaceholder = empty ? "Search collections and papers…" : "Add more…";

  return (
    <div className="composer-wrap" ref={wrapRef}>
      <form className={`composer${picker ? " composer--picking" : ""}${disabled ? " composer--disabled" : ""}`} onSubmit={submit}>
        <div
          className={`composer__scope${picker === "scope" ? " is-open" : ""}`}
          onMouseDown={(e) => {
            // A click anywhere on the row — a chip, "All papers", the gaps —
            // goes to the field and opens the picker. Buttons keep their own.
            const t = e.target as HTMLElement;
            if (disabled || t.closest("button, input")) return;
            e.preventDefault();
            scopeInputRef.current?.focus();
            setPicker("scope");
          }}
        >
          <span className="composer__scope-label" id="composer-scope-label">Ask about</span>
          <ul className="composer__chips" aria-label="Asking about">
            {empty ? (
              <li className="scope-chip scope-chip--all">
                <span className="scope-chip__icon"><IconLibrary /></span>
                All papers
                <span className="scope-chip__count">{sources.docs.length}</span>
              </li>
            ) : (
              chips.map((chip) => {
                const id = chipId(chip.kind, chip.key);
                return (
                  <li
                    key={id}
                    className={`scope-chip scope-chip--${chip.kind}${activeChip === id ? " is-active" : ""}`}
                    title={chip.title}
                  >
                    <span className="scope-chip__icon" style={chip.color ? { color: chip.color } : undefined}>
                      {chip.kind === "collection" ? <IconFolder /> : chip.kind === "shared" ? <IconPeople /> : <IconDoc />}
                    </span>
                    <span className="scope-chip__label">{chip.label}</span>
                    <button
                      type="button"
                      tabIndex={-1}
                      className="scope-chip__remove"
                      aria-label={`Remove ${chip.label}`}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => apply(chip.kind, chip.key)}
                    >
                      <IconClose />
                    </button>
                  </li>
                );
              })
            )}
          </ul>
          <input
            ref={scopeInputRef}
            className="composer__scope-input"
            value={scopeQuery}
            placeholder={scopePlaceholder}
            disabled={disabled}
            role="combobox"
            aria-labelledby="composer-scope-label"
            aria-expanded={picker === "scope"}
            aria-controls={picker === "scope" ? listboxId : undefined}
            aria-autocomplete="list"
            aria-activedescendant={picker === "scope" ? activeOption : undefined}
            aria-describedby="composer-scope-help"
            autoComplete="off"
            spellCheck={false}
            onFocus={() => { if (picker !== "scope") setPicker("scope"); setMention(null); }}
            onBlur={() => { setActiveChip(null); }}
            onClick={() => { if (picker !== "scope") setPicker("scope"); }}
            onChange={(e) => { setScopeQuery(e.target.value); setActiveChip(null); if (picker !== "scope") setPicker("scope"); }}
            onKeyDown={onScopeKeyDown}
          />
          <span id="composer-scope-help" className="sr-only">
            Type to search. Enter adds or removes the highlighted result. Left arrow or Backspace steps onto picked items; Backspace again removes one. Control Backspace clears them all. Tab moves on to the question.
          </span>
          {!picker && !disabled && chips.length === 0 && (
            <kbd className="composer__scope-kbd" aria-hidden="true">{isMac ? "⌘" : "Ctrl"} K</kbd>
          )}
          {chips.length >= 2 && (
            <button
              type="button"
              tabIndex={-1}
              className="scope-clear"
              onMouseDown={(e) => e.preventDefault()}
              onClick={clearScope}
            >
              Clear
            </button>
          )}
        </div>

        <textarea
          ref={textareaRef}
          className="composer__input"
          rows={2}
          value={query}
          placeholder={placeholder}
          disabled={disabled}
          autoFocus={!disabled}
          aria-label="Your question"
          role={picker === "mention" ? "combobox" : undefined}
          aria-expanded={picker === "mention" ? true : undefined}
          aria-controls={picker === "mention" ? listboxId : undefined}
          aria-activedescendant={picker === "mention" ? activeOption : undefined}
          onFocus={() => { warmSearch(); if (picker === "scope") closePicker(); }}
          onChange={(e) => { warmSearch(); setQuery(e.target.value); syncMention(e.target.value, e.target.selectionStart); }}
          onSelect={(e) => syncMention(e.currentTarget.value, e.currentTarget.selectionStart)}
          onKeyDown={onKeyDown}
        />

        <div className="composer__foot">
          <span className="composer__count" aria-live="polite">
            {!disabled && (empty
              ? <>Type <kbd>@</kbd> to pick papers inline</>
              : <>Answering from <strong>{docCount}</strong> {docCount === 1 ? "paper" : "papers"}</>)}
          </span>
          <button type="submit" className="composer__send" disabled={disabled || outOfCredits || !query.trim()} aria-label="Ask">
            Ask
            <kbd aria-hidden="true">↵</kbd>
          </button>
        </div>

        {picker && (
          <ScopePicker
            ref={pickerRef}
            id={listboxId}
            mode={picker}
            query={picker === "mention" ? mention?.query ?? "" : scopeQuery}
            scope={scope}
            sources={sources}
            onToggle={onPick}
            onClose={() => {
              if (picker === "mention") { closePicker(); textareaRef.current?.focus(); }
              else closePicker();
            }}
            onActiveChange={setActiveOption}
          />
        )}
        <span className="sr-only" aria-live="polite">{announce}</span>
      </form>
      {outOfCredits && !disabled && <AICreditsBlockedNote credits={credits} />}

      {/* The row's place is kept while it is empty: the page centres the
          composer, which would otherwise jump up when the chips appear. */}
      {!disabled && (
        <div className="scope-suggest-slot">
        {suggestions.length > 0 && (
        <div className="scope-suggest" role="group" aria-label="Suggested sources">
          <span className="scope-suggest__label">
            Focus on
          </span>
          {suggestions.map((s) => (
            <button
              key={`${s.kind}:${s.key}`}
              type="button"
              className="scope-suggest__chip"
              onClick={() => apply(s.kind, s.key)}
              title={s.label}
            >
              {s.kind === "collection" ? <IconFolder /> : <IconDoc />}
              <span>{s.label}</span>
              <IconPlus />
            </button>
          ))}
        </div>
        )}
        </div>
      )}

      {disabled && <EmptyLibraryStart />}
    </div>
  );
}
