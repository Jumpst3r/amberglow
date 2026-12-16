import { Link, useLocation } from "react-router-dom";
import { creditsLeft, creditsLevel, creditsPercent, renewalDay, type AICredits } from "../lib/aiCredits";
import { fillPercent, formatBytes, storageLevel, type StorageUsage } from "../lib/storage";
import { overlayLinkState } from "../lib/overlayRoutes";

type Level = "ok" | "warning" | "full";

interface Props {
  usage: StorageUsage | null;
  credits: AICredits | null;
}

/**
 * The account's limits at the foot of the sidebar: storage and this month's
 * AI credits, one line each.
 *
 * Below every section because the limits are on the account, not on the
 * shelf being looked at, and they matter most just before an upload or a
 * question, which can start from anywhere. At rest each is a ring and a
 * figure; a line of words is added only once a limit is close, so a reader
 * with room to spare sees two quiet lines rather than two bars and their
 * captions.
 *
 * A limit the account doesn't have isn't shown, and nothing renders until a
 * reading arrives: a ring that sweeps up from zero on every page load would
 * read as a library that was just emptied.
 */
export default function UsageMeter({ usage, credits }: Props) {
  const location = useLocation();
  const storage = usage && usage.limit_bytes ? usage : null;
  const ai = credits && credits.limit_credits ? credits : null;
  if (!storage && !ai) return null;

  let storageRow = null;
  if (storage) {
    const level = storageLevel(storage);
    const free = `${formatBytes(storage.remaining_bytes)} free`;
    // The trash is the cheapest space to recover, so it is named once there
    // is a reason to go looking for space at all.
    const trash = storage.trash_bytes > 0 ? ` · ${formatBytes(storage.trash_bytes)} in the trash` : "";
    const note = level === "full" ? `Library full${trash}` : level === "warning" ? `${free}${trash}` : "";
    storageRow = (
      <Row
        label="Storage"
        level={level}
        percent={fillPercent(storage)}
        figures={`${formatBytes(storage.used_bytes)} / ${formatBytes(storage.limit_bytes)}`}
        title={level === "full" ? "Library full. Free up space to upload." : `${formatBytes(storage.used_bytes)} of ${formatBytes(storage.limit_bytes)} used · ${free}`}
        valueText={`${formatBytes(storage.used_bytes)} of ${formatBytes(storage.limit_bytes)} used`}
        note={note}
      />
    );
  }

  let aiRow = null;
  if (ai) {
    const level = creditsLevel(ai);
    const day = renewalDay(ai.resets_at);
    const left = creditsLeft(ai);
    // Full means too little left for one answer, not necessarily nothing.
    const note =
      level === "full"
        ? `Answers paused until ${day ?? "they renew"}`
        : level === "warning"
          ? `${left.toLocaleString()} left${day ? ` · renew ${day}` : ""}`
          : "";
    aiRow = (
      <Row
        label="AI credits"
        level={level}
        percent={creditsPercent(ai)}
        figures={`${ai.used_credits.toLocaleString()} / ${ai.limit_credits.toLocaleString()}`}
        title={`${left.toLocaleString()} of ${ai.limit_credits.toLocaleString()} credits left this month${day ? ` · they renew on ${day}` : ""}`}
        valueText={`${ai.used_credits.toLocaleString()} of ${ai.limit_credits.toLocaleString()} AI credits used this month`}
        note={note}
        to="/settings/ai-credits"
        linkState={overlayLinkState(location)}
      />
    );
  }

  return (
    <div className="usage-meter" role="group" aria-label="Account limits">
      {storageRow}
      {aiRow}
    </div>
  );
}

interface RowProps {
  label: string;
  level: Level;
  percent: number;
  figures: string;
  title: string;
  valueText: string;
  /** One line under the row, once the limit is close. */
  note?: string;
  to?: string;
  linkState?: unknown;
}

function Row({ label, level, percent, figures, title, valueText, note, to, linkState }: RowProps) {
  const body = (
    <>
      <Ring percent={percent} label={`${label} used`} valueText={valueText} />
      <span className="usage-meter__label">{label}</span>
      <span className="usage-meter__figures">{figures}</span>
      {note && <span className="usage-meter__note">{note}</span>}
    </>
  );
  const className = `usage-meter__row usage-meter__row--${level}`;
  return to ? (
    <Link className={className} to={to} state={linkState} title={title}>
      {body}
    </Link>
  ) : (
    <div className={className} title={title}>
      {body}
    </div>
  );
}

// r = 5.5 in a 14px box leaves room for the 2px stroke.
const RADIUS = 5.5;
const CIRCUMFERENCE = 2 * Math.PI * RADIUS;

function Ring({ percent, label, valueText }: { percent: number; label: string; valueText: string }) {
  // A sliver stays visible above zero so "a little used" doesn't read as
  // "nothing used".
  const shown = percent > 0 ? Math.max(percent, 4) : 0;
  return (
    <svg
      className="usage-meter__ring"
      viewBox="0 0 14 14"
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(percent)}
      aria-valuetext={valueText}
      aria-label={label}
    >
      <circle className="usage-meter__ring-track" cx="7" cy="7" r={RADIUS} />
      <circle
        className="usage-meter__ring-fill"
        cx="7"
        cy="7"
        r={RADIUS}
        strokeDasharray={CIRCUMFERENCE}
        strokeDashoffset={CIRCUMFERENCE * (1 - shown / 100)}
      />
    </svg>
  );
}
