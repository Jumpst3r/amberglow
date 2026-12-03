import { formatBytes, fillPercent, storageLevel, type StorageUsage } from "../lib/storage";

interface Props {
  usage: StorageUsage | null;
}

/**
 * How full the library is, at the foot of the sidebar.
 *
 * It sits below every section rather than inside one because the limit is on
 * the account, not on the shelf being looked at — and because the moment it
 * matters is the moment before an upload, which can start from anywhere.
 *
 * Nothing renders until the first reading arrives: a bar that animates up from
 * zero on every page load would read as a library that just got emptied.
 */
export default function StorageMeter({ usage }: Props) {
  if (!usage || !usage.limit_bytes) return null;

  const percent = fillPercent(usage);
  const level = storageLevel(usage);

  // What to say about the space left. Kept to a line: this is a 250px column,
  // and a three-line paragraph under the bar reads as a warning banner.
  const note =
    level === "full"
      ? "Library full. Free up space to upload."
      : `${formatBytes(usage.remaining_bytes)} free`;

  // The trash is the cheapest space to recover, so it is named once there is a
  // reason to go looking for space at all — and on its own line, because by
  // then the line above it is already the longest thing in the sidebar.
  const trashNote =
    level !== "ok" && usage.trash_bytes > 0
      ? `${formatBytes(usage.trash_bytes)} in the trash`
      : "";

  return (
    <div className={`storage-meter storage-meter--${level}`}>
      <div className="storage-meter__line">
        <span className="storage-meter__label">Storage</span>
        <span className="storage-meter__figures">
          {formatBytes(usage.used_bytes)} / {formatBytes(usage.limit_bytes)}
        </span>
      </div>
      <div
        className="storage-meter__track"
        role="progressbar"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.round(percent)}
        aria-valuetext={`${formatBytes(usage.used_bytes)} of ${formatBytes(usage.limit_bytes)} used`}
        aria-label="Storage used"
      >
        <div className="storage-meter__fill" style={{ width: `${percent}%` }} />
      </div>
      <span className="storage-meter__note">{note}</span>
      {trashNote && <span className="storage-meter__note">{trashNote}</span>}
    </div>
  );
}
