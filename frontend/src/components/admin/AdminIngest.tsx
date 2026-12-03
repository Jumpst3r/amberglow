import { useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { adminSend, useAdminData } from "./useAdminData";
import { BarList, Badge, Empty, ErrorBanner, Grid, Kpi, LastUpdated, PageHeader, Panel, RefreshButton, Segmented } from "./ui";
import { fmtDateTime, fmtInt, fmtRelative } from "./format";
import type { FailedJob, IngestHealth } from "./types";

const WINDOWS = [7, 30, 90] as const;

const TYPE_LABEL: Record<string, string> = {
  pdf: "PDF upload",
  import: "Import",
  zotero_import: "Zotero import",
  bib_import: "BibTeX import",
};

function typeLabel(t: string) {
  return TYPE_LABEL[t] ?? t.replace(/_/g, " ");
}

/** One failed job: what failed, for whom, and what can be done about it. */
function FailedRow({
  j,
  selected,
  onSelect,
  busy,
  onRetry,
  onDismiss,
}: {
  j: FailedJob;
  selected: boolean;
  onSelect: (on: boolean) => void;
  busy: boolean;
  onRetry: () => void;
  onDismiss: () => void;
}) {
  const canRetry = j.type === "pdf" && j.status === "failed";
  return (
    <tr className={selected ? "is-selected" : undefined}>
      <td className="admin-table__check">
        <input type="checkbox" checked={selected} onChange={(e) => onSelect(e.target.checked)} aria-label={`Select ${typeLabel(j.type)} job ${j.id}`} />
      </td>
      <td>
        <span className="admin-cell-title" title={j.id}>{typeLabel(j.type)}</span>
        <span className="admin-cell-sub">
          <Link className="admin-link" to={`/console/users?user=${encodeURIComponent(j.user_id)}`}>
            {j.user_id}
          </Link>
        </span>
      </td>
      <td className="admin-ingest__error">
        <span className="admin-ingest__badges">
          <Badge tone={j.status === "abandoned" ? "warn" : "bad"}>{j.status === "abandoned" ? "Abandoned" : "Failed"}</Badge>
          <span className="muted">{typeLabel(j.type)}</span>
          <span className="muted" title={fmtDateTime(j.updated_at)}>· {fmtRelative(j.updated_at)}</span>
        </span>
        <span className="admin-ingest__msg" title={j.error}>
          {j.error || "No error message recorded."}
        </span>
      </td>
      <td className="admin-table__actions">
        {canRetry && (
          <button type="button" className="admin-btn admin-btn--sm" onClick={onRetry} disabled={busy} title="Re-run the upload as its owner">
            Retry
          </button>
        )}
        <button type="button" className="admin-btn admin-btn--sm admin-btn--ghost" onClick={onDismiss} disabled={busy}>
          Dismiss
        </button>
      </td>
    </tr>
  );
}

export default function AdminIngest() {
  const [params, setParams] = useSearchParams();
  const daysParam = Number(params.get("days"));
  const days = (WINDOWS as readonly number[]).includes(daysParam) ? daysParam : 30;
  const { data: h, error, loading, reload, updatedAt } = useAdminData<IngestHealth>(`/api/admin/ingest?days=${days}`, { pollMs: 60_000 });
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [busy, setBusy] = useState<Set<string>>(new Set());
  const [actionError, setActionError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const failed = useMemo(() => h?.failed ?? [], [h]);
  const visibleSelected = failed.filter((j) => selected.has(j.id)).map((j) => j.id);
  const allSelected = failed.length > 0 && visibleSelected.length === failed.length;

  const mark = (ids: string[], on: boolean) =>
    setBusy((prev) => {
      const next = new Set(prev);
      ids.forEach((id) => (on ? next.add(id) : next.delete(id)));
      return next;
    });

  const run = (ids: string[], what: () => Promise<unknown>, done: string) => {
    mark(ids, true);
    setActionError(null);
    setNotice(null);
    what()
      .then(() => {
        setNotice(done);
        setSelected((prev) => {
          const next = new Set(prev);
          ids.forEach((id) => next.delete(id));
          return next;
        });
        reload();
      })
      .catch((e: Error) => setActionError(e.message))
      .finally(() => mark(ids, false));
  };

  const dismiss = (ids: string[]) =>
    run(ids, () => adminSend("/api/admin/failed-jobs/dismiss", "POST", { ids }), ids.length === 1 ? "Dismissed." : `Dismissed ${fmtInt(ids.length)} jobs.`);
  const retry = (id: string) => run([id], () => adminSend(`/api/admin/failed-jobs/${id}/retry`), "Queued again. The owner sees it in their uploads.");

  const typeTotal = h ? h.job_failures.reduce((a, r) => a + r.count, 0) : 0;
  const oldestMin = h?.oldest_pdf_queued ? (Date.now() - new Date(h.oldest_pdf_queued).getTime()) / 60_000 : 0;

  return (
    <>
      <PageHeader
        title="Ingest & failed jobs"
        description="Uploads and imports that did not finish, and why. Retry a failed upload as its owner, or dismiss it once you have looked, so the sidebar badge only counts what still needs you."
        actions={
          <div className="admin-toolbar">
            <Segmented<number> label="Window" value={days} options={WINDOWS.map((d) => ({ value: d, label: `${d} days` }))} onChange={(d) => setParams(d === 30 ? {} : { days: String(d) })} />
            <LastUpdated at={updatedAt} />
            <RefreshButton onClick={reload} loading={loading} />
          </div>
        }
      />
      {error && <ErrorBanner message={error} onRetry={reload} />}

      <Grid cols={4}>
        <Kpi
          label="To review"
          value={fmtInt(h?.failed_total)}
          loading={!h}
          tone={h ? (h.failed_total > 0 ? "warn" : "good") : undefined}
          toneLabel={h && h.failed_total === 0 ? "Clear" : "Open"}
          foot={h ? `${fmtInt(h.dismissed)} dismissed in ${days} days` : null}
        />
        <Kpi label="Failures" value={fmtInt(typeTotal)} loading={!h} foot={h ? `failed or abandoned, last ${days} days` : null} />
        <Kpi
          label="PDFs queued"
          value={fmtInt(h?.pdf_queue_depth)}
          loading={!h}
          tone={h && h.pdf_queue_depth > 0 && oldestMin > 30 ? "bad" : undefined}
          toneLabel="Stalled"
          foot={h ? (h.oldest_pdf_queued ? `oldest ${fmtRelative(h.oldest_pdf_queued)}` : "queue empty") : null}
        />
        <Kpi label="Upload failures" value={fmtInt(h?.pdf_failures.reduce((a, r) => a + r.count, 0))} loading={!h} foot="PDF processing, by reason below" />
      </Grid>

      <Grid cols={2}>
        <Panel title="Why PDFs fail" description="First line of each error, grouped.">
          {h ? (
            h.pdf_failures.length > 0 ? (
              <BarList rows={h.pdf_failures.map((r) => ({ key: r.key, label: <span className="admin-cell-title" title={r.key}>{r.key}</span>, value: r.count }))} format={fmtInt} color="var(--status-bad)" />
            ) : (
              <Empty>No PDF failures in this window.</Empty>
            )
          ) : (
            <Empty>{loading ? "Loading…" : "No data"}</Empty>
          )}
        </Panel>
        <Panel title="By job type" description="Failed or abandoned jobs, including dismissed ones.">
          {h ? (
            h.job_failures.length > 0 ? (
              <BarList rows={h.job_failures.map((r) => ({ key: r.key, label: typeLabel(r.key), value: r.count }))} format={fmtInt} color="var(--viz-other)" />
            ) : (
              <Empty>Nothing failed in this window.</Empty>
            )
          ) : (
            <Empty>{loading ? "Loading…" : "No data"}</Empty>
          )}
        </Panel>
      </Grid>

      <Panel
        flush
        title={`Failed jobs${h && h.failed_total ? ` (${fmtInt(h.failed_total)})` : ""}`}
        description="Newest first. Retry is offered for PDF uploads whose file is still stored."
        actions={
          failed.length > 0 && (
            <div className="admin-toolbar">
              <label className="admin-check">
                <input type="checkbox" checked={allSelected} onChange={(e) => setSelected(e.target.checked ? new Set(failed.map((j) => j.id)) : new Set())} />
                Select all
              </label>
              <button type="button" className="admin-btn admin-btn--sm" disabled={visibleSelected.length === 0} onClick={() => dismiss(visibleSelected)}>
                Dismiss{visibleSelected.length ? ` ${fmtInt(visibleSelected.length)}` : ""}
              </button>
            </div>
          )
        }
      >
        {(actionError || notice) && (
          <div className="admin-panel__note">
            {actionError ? <ErrorBanner message={actionError} /> : <span className="admin-note admin-note--good" role="status">{notice}</span>}
          </div>
        )}
        {!h ? (
          <Empty>{loading ? "Loading…" : "No data"}</Empty>
        ) : failed.length === 0 ? (
          <Empty>Nothing to review. Every failure in this window has been dismissed or retried.</Empty>
        ) : (
          <div className="admin-table-wrap">
            <table className="admin-table admin-table--top admin-table--cards admin-table--ingest">
              <thead>
                <tr>
                  <th className="admin-table__check" aria-label="Select" />
                  <th>Job</th>
                  <th>What happened</th>
                  <th className="admin-table__actions" aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {failed.map((j) => (
                  <FailedRow
                    key={j.id}
                    j={j}
                    selected={selected.has(j.id)}
                    onSelect={(on) =>
                      setSelected((prev) => {
                        const next = new Set(prev);
                        if (on) next.add(j.id);
                        else next.delete(j.id);
                        return next;
                      })
                    }
                    busy={busy.has(j.id)}
                    onRetry={() => retry(j.id)}
                    onDismiss={() => dismiss([j.id])}
                  />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
    </>
  );
}
