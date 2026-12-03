import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { adminNav } from "./adminNav";
import { authFetch } from "../../lib/authFetch";
import type { UsersOverviewPage } from "./types";
import { rankCommands } from "./commandRank";

interface Command {
  id: string;
  label: string;
  hint: string;
  to: string;
  haystack: string;
}

/**
 * Ctrl+K / ⌘K anywhere in the console: jump to a page or open an account.
 * Accounts are loaded the first time the palette opens.
 */
export default function AdminCommandPalette() {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const [users, setUsers] = useState<UsersOverviewPage["users"] | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const navigate = useNavigate();

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        // Reset here, not in an effect on `open`: an effect runs after the
        // first keystroke typed straight after the shortcut, and wiped it.
        setQuery("");
        setActive(0);
        setOpen((v) => !v);
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  useEffect(() => {
    if (!open) return;
    if (users === null) {
      authFetch("/api/admin/users-overview", { credentials: "include" })
        .then((r) => (r.ok ? r.json() : null))
        .then((d: UsersOverviewPage | null) => setUsers(d?.users ?? []))
        .catch(() => setUsers([]));
    }
  }, [open, users]);

  const commands = useMemo<Command[]>(() => {
    const pages = adminNav().flatMap((g) =>
      g.items.map((i) => ({ id: `page:${i.to}`, label: i.label, hint: g.label, to: i.to, haystack: `${i.label} ${g.label} ${i.keywords ?? ""}` })),
    );
    const people = (users ?? []).map((u) => ({
      id: `user:${u.user_id}`,
      label: u.display_name ? `${u.display_name} (${u.user_id})` : u.user_id,
      hint: `Account · ${u.status}`,
      to: `/console/users?user=${encodeURIComponent(u.user_id)}`,
      haystack: `${u.user_id} ${u.display_name ?? ""} ${u.email ?? ""} ${u.status}`,
    }));
    return [...pages, ...people];
  }, [users]);

  const results = rankCommands(commands, query);

  if (!open) return null;

  const go = (c: Command | undefined) => {
    if (!c) return;
    setOpen(false);
    navigate(c.to);
  };

  return (
    <div className="admin-palette" role="presentation" onClick={() => setOpen(false)}>
      <div className="admin-palette__panel" role="dialog" aria-modal="true" aria-label="Go to" onClick={(e) => e.stopPropagation()}>
        <input
          ref={inputRef}
          autoFocus
          className="admin-palette__input"
          placeholder="Go to a page or account…"
          value={query}
          aria-controls="admin-palette-list"
          aria-activedescendant={results[active] ? `admin-cmd-${active}` : undefined}
          onChange={(e) => {
            setQuery(e.target.value);
            setActive(0);
          }}
          onKeyDown={(e) => {
            if (e.key === "Escape") setOpen(false);
            else if (e.key === "ArrowDown") {
              e.preventDefault();
              setActive((a) => Math.min(a + 1, results.length - 1));
            } else if (e.key === "ArrowUp") {
              e.preventDefault();
              setActive((a) => Math.max(a - 1, 0));
            } else if (e.key === "Enter") go(results[active]);
          }}
        />
        <ul id="admin-palette-list" className="admin-palette__list" role="listbox">
          {results.length === 0 && <li className="admin-palette__empty">{users === null ? "Loading accounts…" : "No matches."}</li>}
          {results.map((c, i) => (
            <li
              key={c.id}
              id={`admin-cmd-${i}`}
              role="option"
              aria-selected={i === active}
              className={`admin-palette__item${i === active ? " admin-palette__item--active" : ""}`}
              onMouseEnter={() => setActive(i)}
              onClick={() => go(c)}
            >
              <span>{c.label}</span>
              <small>{c.hint}</small>
            </li>
          ))}
        </ul>
        <div className="admin-palette__foot">↑↓ to move · Enter to open · Esc to close</div>
      </div>
    </div>
  );
}
