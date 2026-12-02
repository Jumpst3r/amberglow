import { useEffect, useState } from "react";
import { fetchActivity, type ActivityEntry } from "../../lib/sharing";
import { avatarSrc } from "../../lib/avatar";

interface ActivityFeedProps {
  collectionId: string;
}

function formatRelativeTime(dateStr: string): string {
  const now = Date.now();
  const then = new Date(dateStr).getTime();
  const diff = now - then;
  const mins = Math.floor(diff / 60000);
  if (mins < 1) return "just now";
  if (mins < 60) return `${mins}m ago`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `${hrs}h ago`;
  const days = Math.floor(hrs / 24);
  if (days < 7) return `${days}d ago`;
  return new Date(dateStr).toLocaleDateString();
}

function actionLabel(action: string, detail: Record<string, string>): string {
  switch (action) {
    case "highlight_created": {
      const text = detail.selected_text ?? "";
      const docName = detail.document_name ?? "";
      const preview = text.length > 60 ? text.slice(0, 57) + "..." : text;
      return `highlighted "${preview}"${docName ? ` in ${docName}` : ""}`;
    }
    case "highlight_deleted":
      return `removed a highlight${detail.document_name ? ` from ${detail.document_name}` : ""}`;
    case "note_added":
      return `added a note${detail.document_name ? ` on ${detail.document_name}` : ""}`;
    default:
      return action.replace(/_/g, " ");
  }
}

export default function ActivityFeed({ collectionId }: ActivityFeedProps) {
  const [entries, setEntries] = useState<ActivityEntry[]>([]);
  const [loading, setLoading] = useState(true);
  const [limit, setLimit] = useState(20);

  useEffect(() => {
    setLoading(true);
    fetchActivity(collectionId, limit)
      .then((data) => setEntries(data))
      .finally(() => setLoading(false));
  }, [collectionId, limit]);

  if (loading && entries.length === 0) {
    return (
      <div className="activity-feed">
        <div className="activity-feed__loading"><span className="spinner" /></div>
      </div>
    );
  }

  if (entries.length === 0) {
    return (
      <div className="activity-feed">
        <p className="activity-feed__empty">No activity yet in this shared collection.</p>
      </div>
    );
  }

  return (
    <div className="activity-feed">
      <h4 className="activity-feed__title">Recent activity</h4>
      <div className="activity-feed__list">
        {entries.map((entry) => (
          <div key={entry.id} className="activity-feed__item">
            {entry.user_avatar ? (
              <img className="activity-feed__avatar" src={avatarSrc(entry.user_avatar)} alt="" />
            ) : (
              <span className="activity-feed__avatar activity-feed__avatar--placeholder">
                {entry.user_name.charAt(0).toUpperCase()}
              </span>
            )}
            <div className="activity-feed__content">
              <span className="activity-feed__name">{entry.user_name}</span>{" "}
              <span className="activity-feed__action">{actionLabel(entry.action, entry.detail)}</span>
            </div>
            <span className="activity-feed__time">{formatRelativeTime(entry.created_at)}</span>
          </div>
        ))}
      </div>
      {entries.length >= limit && (
        <button className="activity-feed__more" onClick={() => setLimit((l) => l + 20)}>
          Load more
        </button>
      )}
    </div>
  );
}
