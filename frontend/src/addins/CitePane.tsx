import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  type CitationLocale,
  type CslItem,
  type DocumentStyleId,
  isCitationLocale,
  isDocumentStyle,
  loadStyleMeta,
  preloadCitationEngine,
  styleMeta,
} from "../lib/csl";
import { AuthError, type CitationApi, type NoticeUpdate, createApi } from "./api";
import CiteView from "./CiteView";
import { onCommandNews } from "./commandNews";
import Connect from "./Connect";
import type { DocHost } from "./host";
import { Icon, type IconName } from "./icons";
import type { Notices } from "./notices";
import PrefsView, { type DocumentPrefs } from "./PrefsView";
import { toBibtex, toRis } from "./references";
import { citedPapers, syncDocument, unlinkDocument } from "./sync";
import { type Run, type Status, appUrl, copyText, noticeSummary, plural } from "./ui-helpers";

interface Props {
  host: DocHost;
}

type View = "cite" | "preferences";

/** The view the pane opens on: the ribbon's Document Preferences button
 *  opens it with ?view=preferences. */
function initialView(): View {
  try {
    return new URLSearchParams(window.location.search).get("view") === "preferences" ? "preferences" : "cite";
  } catch {
    return "cite";
  }
}

/**
 * The Word add-in's citation pane.
 * Laid out the way people who have used a reference manager in Word expect:
 * Add/Edit Citation is the pane's main view (a search bar that collects
 * papers as bubbles), Document Preferences holds the style and language,
 * and the toolbar along the bottom repeats the ribbon: Bibliography and
 * Preferences, then Refresh, Unlink and the rest under More. Preferences is
 * a screen pushed over the citation view, with its own back button and
 * Cancel/Apply, so the toolbar steps aside while it is open.
 */
export default function CitePane({ host }: Props) {
  const [token, setToken] = useState<string | null | undefined>(undefined);
  const [view, setViewState] = useState<View>(initialView);
  const [style, setStyle] = useState<DocumentStyleId>("apa");
  const [locale, setLocale] = useState<CitationLocale>("en-US");
  const [bibHeading, setBibHeading] = useState(false);
  const [linkCitations, setLinkCitations] = useState(false);
  const [hasBib, setHasBib] = useState(false);
  const [stale, setStale] = useState<string[]>([]);
  const [status, setStatus] = useState<Status>({ kind: "idle" });
  const [menu, setMenu] = useState(false);
  const [confirmUnlink, setConfirmUnlink] = useState(false);
  // Bumped after every action, so the lists showing the document reload.
  const [revision, setRevision] = useState(0);

  // Retractions and published versions, from every answer that carries them
  // (the library index, the CSL of cited papers). The ref is read right
  // after a refresh, before React has re-rendered with the state.
  const [notices, setNotices] = useState<Notices>({});
  const noticesRef = useRef<Notices>({});
  const mergeNotices = useCallback((update: NoticeUpdate) => {
    const next = { ...noticesRef.current };
    for (const [id, n] of Object.entries(update)) {
      if (n) next[id] = n;
      else delete next[id];
    }
    noticesRef.current = next;
    setNotices(next);
  }, []);
  const api: CitationApi | null = useMemo(() => (token ? createApi(token, "", mergeNotices) : null), [token, mergeNotices]);
  // Stable, so Document Preferences keeps the choices being made in it: it
  // resets its draft whenever this changes.
  const prefs = useMemo(() => ({ style, locale, bibHeading, linkCitations }), [style, locale, bibHeading, linkCitations]);
  const busy = status.kind === "busy";

  // A message about one screen is stale on the next.
  const setView = useCallback((v: View) => {
    setViewState(v);
    setStatus((s) => (s.kind === "busy" ? s : { kind: "idle" }));
  }, []);

  // What Preferences shows its preview with, and how many citations Apply
  // restyles: read from the document each time it opens.
  const [prefsDoc, setPrefsDoc] = useState<{ sample?: CslItem; citations: number }>({ citations: 0 });
  useEffect(() => {
    if (view !== "preferences") return;
    let live = true;
    Promise.all([citedPapers(host), host.listCitations()]).then(
      ([papers, marks]) => {
        if (!live) return;
        const first = papers.find((p) => p.item?.title && Array.isArray(p.item.author ?? p.item.editor));
        setPrefsDoc({ sample: first?.item ? { ...first.item, id: first.id } : undefined, citations: marks.length });
      },
      () => {},
    );
    return () => { live = false; };
  }, [view, host, revision]);

  // A served style's name is in the style index, fetched on demand.
  const [styleLabel, setStyleLabel] = useState("");
  useEffect(() => {
    const known = styleMeta(style);
    setStyleLabel(known?.label ?? style.slice(4));
    if (known) return;
    let live = true;
    loadStyleMeta(style).then((m) => { if (live) setStyleLabel(m.label); }, () => {});
    return () => { live = false; };
  }, [style]);

  const readDocument = useCallback(async () => {
    const [data, bib] = await Promise.all([host.loadData().catch(() => null), host.hasBibliography().catch(() => false)]);
    if (data && isDocumentStyle(data.style)) setStyle(data.style);
    if (data?.locale && isCitationLocale(data.locale)) setLocale(data.locale);
    setBibHeading(Boolean(data?.bibHeading));
    setLinkCitations(Boolean(data?.linkCitations));
    setHasBib(bib);
  }, [host]);

  useEffect(() => {
    preloadCitationEngine();
    host.getToken().then((t) => setToken(t), () => setToken(null));
    void readDocument();
  }, [host, readDocument]);

  // A ribbon command changed the document: say what it did, and read it again.
  useEffect(() => onCommandNews(({ text }) => {
    setStatus({ kind: "ok", text });
    void readDocument();
    setRevision((r) => r + 1);
  }), [readDocument]);

  const fail = useCallback(async (err: unknown) => {
    if (err instanceof AuthError) {
      await host.setToken(null).catch(() => {});
      setToken(null);
      setStatus({ kind: "error", text: "Your connection to Amberglow expired or was revoked. Connect again." });
      return;
    }
    console.error("citation pane", err);
    setStatus({ kind: "error", text: err instanceof Error && err.message ? err.message : "Something went wrong." });
  }, [host]);

  const run: Run = useCallback(async (busyText, action) => {
    setStatus({ kind: "busy", text: busyText });
    try {
      setStatus({ kind: "ok", text: await action() });
    } catch (err) {
      await fail(err);
    } finally {
      // The document is the truth: someone may have deleted the bibliography
      // by hand, or a co-author changed the style.
      await readDocument();
      setRevision((r) => r + 1);
    }
  }, [fail, readDocument]);

  const staleNote = (ids: string[]) =>
    ids.length > 0 ? ` ${plural(ids.length, "paper")} kept the details saved in this document.` : "";
  const unknownNote = (n: number) =>
    n > 0 ? ` ${plural(n, "citation")} added by a co-author will update once their changes reach you.` : "";

  const refresh = () => run("Updating citations…", async () => {
    const r = await syncDocument(host, api, { fetch: true });
    setStale(r.stale);
    return `Updated ${plural(r.citations, "citation")}.${staleNote(r.stale)}${unknownNote(r.unknown)}${noticeSummary(r.cited, noticesRef.current)}`;
  });

  const bibliography = () => run("Writing the bibliography…", async () => {
    const existed = await host.hasBibliography();
    const r = await syncDocument(host, api, { fetch: true, createBibliography: true });
    setStale(r.stale);
    return `Bibliography ${existed ? "updated" : "inserted"}.${staleNote(r.stale)}${noticeSummary(r.cited, noticesRef.current)}`;
  });

  const applyPrefs = (opts: Partial<DocumentPrefs>) => {
    if (opts.style) setStyle(opts.style);
    if (opts.locale) setLocale(opts.locale);
    if (opts.bibHeading !== undefined) setBibHeading(opts.bibHeading);
    if (opts.linkCitations !== undefined) setLinkCitations(opts.linkCitations);
    setView("cite");
    void run("Restyling…", async () => {
      const r = await syncDocument(host, api, opts);
      const label = styleMeta(opts.style ?? style)?.label;
      return opts.style ? `Switched to ${label}.${unknownNote(r.unknown)}` : `Updated ${plural(r.citations, "citation")}.`;
    });
  };

  const unlink = () => run("Unlinking…", async () => {
    setConfirmUnlink(false);
    await unlinkDocument(host);
    return "Citations are now plain text. Undo in your editor to bring them back.";
  });

  const copy = (format: "bibtex" | "ris") => run("Copying…", async () => {
    const papers = await citedPapers(host);
    const items = papers.flatMap((p) => (p.item ? [p.item] : []));
    if (!items.length) return "This document cites no papers yet.";
    await copyText(format === "bibtex" ? toBibtex(items) : toRis(items));
    return `Copied ${plural(items.length, "reference")} as ${format === "bibtex" ? "BibTeX" : "RIS"}.`;
  });

  const connect = async (t: string) => {
    await host.setToken(t);
    setStatus({ kind: "idle" });
    setToken(t);
  };

  const disconnect = async () => {
    // Revoke first, so the key is dead even if it lingers in storage. A key
    // the server already refuses is dead; any other failure leaves it live,
    // so say where to revoke it rather than imply it is gone.
    const revoked = await (api?.revoke() ?? Promise.resolve()).then(
      () => true,
      (err: unknown) => err instanceof AuthError,
    );
    await host.setToken(null);
    setToken(null);
    setStatus(revoked
      ? { kind: "idle" }
      : { kind: "error", text: "Disconnected here, but Amberglow could not be reached to revoke the key. Revoke it under Settings to be sure." });
  };

  const open = (url: string) => {
    if (host.openUrl) host.openUrl(url);
    else window.open(url, "_blank", "noopener");
  };

  if (token === undefined) {
    return <div className="pane pane--center"><p className="muted">Loading…</p></div>;
  }

  if (!token) {
    return <Connect host={host} onConnect={connect} error={status.kind === "error" ? status.text : null} />;
  }

  const notesHint = host.notesHint;

  return (
    <div className="pane">
      {view === "preferences" && (
        <header className="bar">
          <button type="button" className="iconbtn" aria-label="Back to citations" onClick={() => setView("cite")}>
            <Icon name="back" />
          </button>
          <h1 className="bar__title">Document Preferences</h1>
        </header>
      )}

      <main className="pane__main">
        {view === "cite" ? (
          <CiteView
            host={host}
            api={api!}
            style={style}
            locale={locale}
            busy={busy}
            run={run}
            fail={fail}
            revision={revision}
            stale={stale}
            notices={notices}
            styleLabel={styleLabel}
            onStyle={() => setView("preferences")}
            onEditStart={() => setStatus((s) => (s.kind === "ok" ? { kind: "idle" } : s))}
          />
        ) : (
          <PrefsView
            current={prefs}
            links={Boolean(host.supportsLinks)}
            noteStyles={Boolean(host.supportsNotes)}
            notesHint={notesHint}
            sample={prefsDoc.sample}
            citations={prefsDoc.citations}
            busy={busy}
            onApply={applyPrefs}
            onCancel={() => setView("cite")}
          />
        )}
      </main>

      <StatusLine status={status} onDismiss={() => setStatus({ kind: "idle" })} />

      {view === "cite" && (
      <nav className="dock" aria-label="Document">
        <DockButton icon="bibliography" label="Bibliography" title={hasBib ? "Update the bibliography" : "Insert the bibliography at the cursor"} disabled={busy} onClick={() => void bibliography()} />
        <DockButton icon="preferences" label="Preferences" title="Document Preferences: style and language" onClick={() => setView("preferences")} />
        <MoreMenu
          open={menu}
          setOpen={setMenu}
          items={[
            { icon: "refresh", label: "Refresh citations", onClick: () => { if (!busy) void refresh(); } },
            { icon: "copy", label: "Copy references as BibTeX", onClick: () => void copy("bibtex"), sep: true },
            { icon: "copy", label: "Copy references as RIS", onClick: () => void copy("ris") },
            ...(host.unlinkCitations ? [{ icon: "unlink" as const, label: "Unlink citations…", onClick: () => setConfirmUnlink(true), sep: true }] : []),
            { icon: "help", label: "Help", onClick: () => open(appUrl("/addins/word/support/")), sep: true },
            { icon: "external", label: "Open Amberglow", onClick: () => open(appUrl("/library")) },
            { icon: "signout", label: "Disconnect", onClick: () => void disconnect() },
          ]}
        />
      </nav>
      )}

      {confirmUnlink && (
        <ConfirmUnlink busy={busy} onConfirm={() => void unlink()} onCancel={() => setConfirmUnlink(false)} />
      )}
    </div>
  );
}

function DockButton({ icon, label, title, disabled, onClick }: {
  icon: IconName; label: string; title: string; disabled?: boolean; onClick: () => void;
}) {
  return (
    <button type="button" className="dock__btn" title={title} disabled={disabled} onClick={onClick}>
      <Icon name={icon} />
      <span>{label}</span>
    </button>
  );
}

interface MenuItem { icon: IconName; label: string; onClick: () => void; sep?: boolean }

function MoreMenu({ open, setOpen, items }: { open: boolean; setOpen: (o: boolean) => void; items: MenuItem[] }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => { if (!ref.current?.contains(e.target as Node)) setOpen(false); };
    const key = (e: KeyboardEvent) => { if (e.key === "Escape") setOpen(false); };
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", key);
    ref.current?.querySelector<HTMLButtonElement>(".menu__item")?.focus();
    return () => { document.removeEventListener("mousedown", close); document.removeEventListener("keydown", key); };
  }, [open, setOpen]);

  const onKey = (e: React.KeyboardEvent) => {
    const all = [...(ref.current?.querySelectorAll<HTMLButtonElement>(".menu__item") ?? [])];
    const at = all.indexOf(document.activeElement as HTMLButtonElement);
    if (e.key === "ArrowDown") { e.preventDefault(); all[(at + 1) % all.length]?.focus(); }
    if (e.key === "ArrowUp") { e.preventDefault(); all[(at - 1 + all.length) % all.length]?.focus(); }
  };

  return (
    <div className="more" ref={ref}>
      <button type="button" className="dock__btn" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
        <Icon name="more" />
        <span>More</span>
      </button>
      {open && (
        <div className="menu" role="menu" onKeyDown={onKey}>
          {items.map((it) => (
            <div key={it.label} role="none">
              {it.sep && <div className="menu__sep" role="separator" />}
              <button type="button" role="menuitem" className="menu__item" onClick={() => { setOpen(false); it.onClick(); }}>
                <Icon name={it.icon} />
                <span>{it.label}</span>
              </button>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function ConfirmUnlink({ busy, onConfirm, onCancel }: { busy: boolean; onConfirm: () => void; onCancel: () => void }) {
  const ref = useRef<HTMLButtonElement>(null);
  useEffect(() => { ref.current?.focus(); }, []);
  return (
    <div className="scrim" onMouseDown={(e) => { if (e.target === e.currentTarget) onCancel(); }}>
      <div className="dialog" role="alertdialog" aria-modal="true" aria-labelledby="unlink-t" aria-describedby="unlink-d" onKeyDown={(e) => { if (e.key === "Escape") onCancel(); }}>
        <span className="dialog__icon" aria-hidden="true"><Icon name="unlink" /></span>
        <h2 id="unlink-t" className="dialog__title">Unlink citations?</h2>
        <p id="unlink-d" className="dialog__text">
          Every citation and the bibliography become plain text, for the version you submit. They will no longer update.
          Undo in your editor straight away if you change your mind.
        </p>
        <div className="dialog__actions">
          <button ref={ref} type="button" className="btn btn--ghost" onClick={onCancel}>Cancel</button>
          <button type="button" className="btn btn--danger" disabled={busy} onClick={onConfirm}>Unlink</button>
        </div>
      </div>
    </div>
  );
}

function StatusLine({ status, onDismiss }: { status: Status; onDismiss: () => void }) {
  // Always rendered, so screen readers announce each new message.
  const text = status.kind === "idle" ? "" : status.text;
  return (
    <div
      className={`toast toast--${status.kind}${text ? " toast--shown" : ""}`}
      role={status.kind === "error" ? "alert" : "status"}
      aria-live={status.kind === "error" ? "assertive" : "polite"}
    >
      {status.kind === "busy" && <span className="toast__spin" aria-hidden="true" />}
      {status.kind === "ok" && <Icon name="check" className="toast__icon" />}
      <span className="toast__text">{text}</span>
      {text && status.kind !== "busy" && (
        <button type="button" className="toast__x" aria-label="Dismiss" onClick={onDismiss}><Icon name="close" /></button>
      )}
    </div>
  );
}
