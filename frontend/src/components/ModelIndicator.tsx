import { useCallback, useEffect, useRef, useState } from "react";
import type { CSSProperties, ReactNode } from "react";
import { createPortal } from "react-dom";
import { authFetch } from "../lib/authFetch";
import { afterBoot } from "../lib/afterBoot";
import { useDocumentVisible, useInterval } from "../hooks/usePolling";
import {
  ROLE_LABEL,
  formatBytes,
  formatPlacement,
  formatSeconds,
  formatUnload,
  indicatorState,
  indicatorSummary,
  isRuntime,
  type ModelRuntime,
} from "../lib/modelRuntime";

/** While the panel is closed the dot only needs to follow loads and unloads. */
const POLL_MS = 15_000;
/** While it is open, the unload countdown and speed should feel live. */
const OPEN_POLL_MS = 5_000;

function anchorTo(rect: DOMRect) {
  // The trigger sits at the foot of the rail: the panel rises from it.
  const vh = window.innerHeight;
  const bottom = Math.max(16, vh - rect.bottom);
  return { left: rect.right + 8, bottom, maxHeight: vh - bottom - 16 };
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="model-ind__row">
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  );
}

function Details({ rt, now }: { rt: ModelRuntime; now: number }) {
  if (!rt.reachable) {
    return (
      <p className="model-ind__note">
        Ollama isn't answering. Answers and uploads wait until it is back; check that it is running.
      </p>
    );
  }
  const chat = rt.loaded.find((m) => m.role === "chat");
  const others = rt.loaded.filter((m) => m !== chat);
  const speed = rt.speed;
  const unload = chat ? formatUnload(chat.expires_at, now) : null;

  return (
    <>
      <section className="model-ind__section" aria-label="Answer model">
        <h3 className="model-ind__model">{chat?.name ?? rt.chat_model}</h3>
        {chat ? (
          <dl className="model-ind__rows">
            {(chat.parameter_size || chat.quantization) && (
              <Row label="Model">{[chat.parameter_size, chat.quantization].filter(Boolean).join(" · ")}</Row>
            )}
            {!!chat.context_length && <Row label="Context">{chat.context_length.toLocaleString()} tokens</Row>}
            <Row label="Memory">
              {formatBytes(chat.size_bytes)} · <span className={chat.gpu_percent < 100 ? "model-ind__warn" : undefined}>{formatPlacement(chat.gpu_percent)}</span>
            </Row>
            <Row label="Unloads">{unload ?? "stays loaded"}</Row>
          </dl>
        ) : (
          <p className="model-ind__note">Not loaded. The next answer loads it first, which can take a while.</p>
        )}
        {chat && chat.gpu_percent < 100 && (
          <p className="model-ind__note model-ind__note--warn">
            Part of the model runs on the CPU, which slows answers. A smaller model, or a smaller
            quantization or context, fits it in GPU memory.
          </p>
        )}
      </section>

      <section className="model-ind__section" aria-label="Speed">
        <h3 className="model-ind__heading">Recent answers</h3>
        {speed ? (
          <dl className="model-ind__rows">
            <Row label="Speed">
              {speed.tokens_per_second > 0
                ? `${speed.tokens_per_second.toFixed(1)} tokens/s`
                : "too short to time"}
              {speed.samples > 1 && <span className="model-ind__muted"> · mean of {speed.samples}</span>}
            </Row>
            <Row label="First token">{formatSeconds(speed.first_token_ms)}</Row>
            {speed.model !== rt.chat_model && <Row label="Model">{speed.model}</Row>}
          </dl>
        ) : (
          <p className="model-ind__note">Nothing timed yet. Ask a question to measure the speed.</p>
        )}
      </section>

      {others.length > 0 && (
        <section className="model-ind__section" aria-label="Also loaded">
          <h3 className="model-ind__heading">Also loaded</h3>
          <ul className="model-ind__others">
            {others.map((m) => (
              <li key={m.name}>
                <span className="model-ind__other-name">{m.name}</span>
                <span className="model-ind__muted">
                  {[m.role ? ROLE_LABEL[m.role] : null, formatBytes(m.size_bytes), formatPlacement(m.gpu_percent)].filter(Boolean).join(" · ")}
                </span>
              </li>
            ))}
          </ul>
        </section>
      )}
    </>
  );
}

/**
 * The local model on the icon rail: a dot for whether the answer model is
 * loaded and on the GPU, and a panel with what Ollama has loaded and how fast
 * answers have been. Admins only, and only when the chat API is Ollama: for
 * any other API the server answers {ollama: false} and nothing renders, nor
 * is it asked again.
 */
export default function ModelIndicator({ enabled, onOpenChange }: { enabled: boolean; onOpenChange?: (open: boolean) => void }) {
  const [rt, setRt] = useState<ModelRuntime | null>(null);
  const [open, setOpen] = useState(false);
  const [anchor, setAnchor] = useState({ left: 0, bottom: 16, maxHeight: 460 });
  const [now, setNow] = useState(() => Date.now());
  const triggerRef = useRef<HTMLButtonElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);

  const load = useCallback(() => {
    authFetch("/api/admin/model-runtime", { credentials: "include" })
      .then((res) => (res.ok ? res.json() : null))
      .then((data: unknown) => {
        if (isRuntime(data)) {
          setRt(data);
          setNow(Date.now());
        }
      })
      .catch(() => { /* a background indicator: try again at the next poll */ });
  }, []);

  useEffect(() => {
    if (!enabled) return;
    return afterBoot(load);
  }, [enabled, load]);

  const visible = useDocumentVisible();
  const local = enabled && !!rt?.ollama;
  useInterval(load, local && visible ? (open ? OPEN_POLL_MS : POLL_MS) : null);

  useEffect(() => { onOpenChange?.(open); }, [open, onOpenChange]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setOpen(false);
        triggerRef.current?.focus();
      }
    };
    const onClick = (e: MouseEvent) => {
      const target = e.target as Node;
      if (panelRef.current?.contains(target) || triggerRef.current?.contains(target)) return;
      setOpen(false);
    };
    document.addEventListener("keydown", onKey);
    document.addEventListener("mousedown", onClick);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.removeEventListener("mousedown", onClick);
    };
  }, [open]);

  if (!local || !rt) return null;

  const toggle = () => {
    if (open) {
      setOpen(false);
      return;
    }
    const rect = triggerRef.current?.getBoundingClientRect();
    if (rect) setAnchor(anchorTo(rect));
    setOpen(true);
    load();
  };

  const state = indicatorState(rt);
  const summary = indicatorSummary(rt);

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        className={`sidebar-rail__btn model-ind__trigger${open ? " active" : ""}`}
        onClick={toggle}
        title={summary}
        aria-label={summary}
        aria-haspopup="dialog"
        aria-expanded={open}
      >
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <rect x="5" y="5" width="14" height="14" rx="2" />
          <rect x="9" y="9" width="6" height="6" rx="1" />
          <path d="M9 2v3M15 2v3M9 19v3M15 19v3M2 9h3M2 15h3M19 9h3M19 15h3" />
        </svg>
        <span className={`model-ind__dot model-ind__dot--${state}`} aria-hidden="true" />
      </button>

      {open &&
        createPortal(
          <div className="inbox-panel-layer">
            <div
              className="inbox-panel model-ind__panel"
              ref={panelRef}
              role="dialog"
              aria-label="Local model"
              style={{
                "--inbox-left": `${anchor.left}px`,
                "--inbox-top": "auto",
                "--inbox-bottom": `${anchor.bottom}px`,
                "--inbox-max-h": `${anchor.maxHeight}px`,
              } as CSSProperties}
            >
              <header className="inbox-panel__header">
                <h2 className="inbox-panel__title">
                  Local model
                  {rt.version && <span className="model-ind__muted model-ind__version">Ollama {rt.version}</span>}
                </h2>
                <button type="button" className="inbox-panel__close" onClick={() => setOpen(false)} aria-label="Close">
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <line x1="18" y1="6" x2="6" y2="18" />
                    <line x1="6" y1="6" x2="18" y2="18" />
                  </svg>
                </button>
              </header>
              <div className="inbox-panel__body model-ind__body">
                <Details rt={rt} now={now} />
                <p className="model-ind__foot">Only admins see this.</p>
              </div>
            </div>
          </div>,
          document.body,
        )}
    </>
  );
}
