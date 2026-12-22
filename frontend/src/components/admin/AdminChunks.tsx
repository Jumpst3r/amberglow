import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { useAdminData } from "./useAdminData";
import { BarList, Badge, Coverage, Empty, ErrorBanner, Grid, Kpi, LastUpdated, PageHeader, Panel, RefreshButton, SimpleTable } from "./ui";
import { STATUS } from "./chartTokens";
import { fmtBytes, fmtCompact, fmtDate, fmtInt, fmtPct, plural } from "./format";
import type { ChunkDistribution, ChunkDocRow, ChunkStats } from "./types";

/**
 * Library health's indexing and storage view: how large documents come out once chunked, how close
 * they come to the per-document embedding limit, and which are stored
 * without being embedded. Diagnostics only — every figure is a counter on a
 * document row, and a document appears by its id alone: no title, file name
 * or text, which are the owner's and not the console's.
 */

const num = (n: number) => fmtInt(Math.round(n));

function UserLink({ id }: { id: string }) {
  return (
    <Link className="admin-link" to={`/console/users?user=${encodeURIComponent(id)}`}>
      {id}
    </Link>
  );
}

/** The skipped/importing marker as a badge; nothing for an indexed row. */
function StateBadge({ d }: { d: ChunkDocRow }) {
  if (d.embedding_skipped === "too_large") return <Badge tone="warn">Over the limit</Badge>;
  if (d.embedding_skipped) return <Badge tone="warn">{d.embedding_skipped === "ai_credits" ? "Out of AI credits" : `Skipped: ${d.embedding_skipped.replace(/_/g, " ")}`}</Badge>;
  if (d.import_state) return <Badge tone="info">Importing</Badge>;
  if (d.has_pdf && d.chunks === 0) return <Badge tone="bad">No reason recorded</Badge>;
  return null;
}

function spreadRow({ label, d, format }: { label: string; d: ChunkDistribution | undefined; format: (n: number) => string }) {
  if (!d) return null;
  return [label, fmtInt(d.count), format(d.mean), format(d.p50), format(d.p90), format(d.p99), format(d.max)];
}

export default function AdminChunks({ switcher }: { switcher: ReactNode }) {
  const { data: s, error, loading, reload, updatedAt } = useAdminData<ChunkStats>("/api/admin/chunk-stats");
  const sm = s?.summary;
  const notEmbedded = sm ? sm.too_large + sm.skipped_other + sm.unexplained : undefined;

  // Only documents that are not in the index have a state to show.
  const docRow = (d: ChunkDocRow, i: number, withState = true) => [
    <code key={`id${i}`} title="Document id">{d.id.slice(0, 8)}</code>,
    <UserLink key={`u${i}`} id={d.user_id} />,
    d.chunks > 0 ? fmtInt(d.chunks) : "—",
    s && d.chunks > 0 ? fmtPct(d.chunks / s.threshold) : "—",
    d.pages > 0 ? fmtInt(d.pages) : "—",
    d.pages > 0 && d.chunks > 0 ? (d.chunks / d.pages).toFixed(1) : "—",
    d.bytes > 0 ? fmtBytes(d.bytes) : "—",
    ...(withState ? [<StateBadge key={`s${i}`} d={d} />] : []),
    fmtDate(d.created_at),
  ];
  const docHead = [
    { label: "Document" },
    { label: "Owner" },
    { label: "Chunks", num: true },
    { label: "Of limit", num: true },
    { label: "Pages", num: true },
    { label: "Chunks/page", num: true },
    { label: "File size", num: true },
    { label: "State" },
    { label: "Added" },
  ];

  return (
    <>
      <PageHeader
        title="Library health"
        description="How large documents are once split into chunks for search, and which ones are not searchable. Documents appear by id only, never by title or content."
        actions={
          <div className="admin-toolbar">
            {switcher}
            <LastUpdated at={updatedAt} />
            <RefreshButton onClick={reload} loading={loading} />
          </div>
        }
      />
      {error && <ErrorBanner message={error} onRetry={reload} />}

      <Grid cols={4}>
        <Kpi
          label="Chunks indexed"
          loading={loading && !s}
          value={fmtCompact(sm?.total_chunks)}
          foot={sm ? `${fmtInt(sm.embedded)} of ${fmtInt(sm.with_pdf)} PDFs searchable` : null}
        />
        <Kpi
          label="Embedding limit"
          loading={loading && !s}
          value={fmtInt(s?.threshold)}
          unit="chunks per PDF"
          foot={s ? `largest so far ${fmtInt(s.chunks.max)}, ${fmtPct(s.chunks.max / s.threshold)} of it` : null}
        />
        <Kpi
          label="Not searchable"
          loading={loading && !s}
          value={fmtInt(notEmbedded)}
          tone={!sm ? undefined : sm.unexplained > 0 ? "bad" : notEmbedded ? "warn" : "good"}
          toneLabel={sm && sm.unexplained > 0 ? `${fmtInt(sm.unexplained)} unexplained` : notEmbedded ? undefined : "None"}
          foot={sm ? `${fmtInt(sm.too_large)} over the limit · ${fmtInt(sm.near_limit)} more within 20% of it` : null}
        />
        <Kpi
          label="Stored PDFs"
          loading={loading && !s}
          value={fmtBytes(sm?.total_bytes)}
          foot={sm ? `${fmtCompact(sm.total_pages)} pages · ${plural(sm.users, "account")}` : null}
        />
      </Grid>

      <Panel title="Where documents stand" description="Every document in a library, by what happened when it was indexed.">
        {!sm ? (
          <Empty>{loading ? "Loading…" : "Not loaded."}</Empty>
        ) : sm.documents === 0 ? (
          <Empty>No documents yet.</Empty>
        ) : (
          <Coverage
            label="Documents"
            note={`${fmtInt(sm.documents)} in all`}
            segments={[
              { label: "Not indexed, no reason recorded", value: sm.unexplained, color: STATUS.bad, hint: "A stored PDF with nothing in the index and no recorded reason. Ingest should never leave this; re-embedding it from Maintenance is the fix." },
              { label: "Over the limit", value: sm.too_large, color: STATUS.warn, hint: `More than ${fmtInt(s?.threshold)} chunks, so stored without embedding: not searchable or chattable.` },
              { label: "Skipped, other", value: sm.skipped_other, color: STATUS.warn, hint: "Stored without embedding for another recorded reason." },
              { label: "Importing", value: sm.importing, color: STATUS.neutral, hint: "Its PDF is still being processed." },
              { label: "No PDF", value: sm.no_pdf, color: STATUS.neutral, hint: "A reference without a file: nothing to embed." },
              { label: "Searchable", value: sm.embedded, color: STATUS.good, hint: "Chunked and in the index." },
            ]}
          />
        )}
      </Panel>

      {s && s.not_embedded.length > 0 && (
        <Panel flush title="Not searchable" description="Stored PDFs with nothing in the index, newest first. Those with no recorded reason can be fixed by re-embedding.">
          <SimpleTable head={docHead} rows={s.not_embedded.map((d, i) => docRow(d, i))} limit={10} />
        </Panel>
      )}

      <Grid cols={2}>
        <Panel title="Chunks per document" description={s ? `Indexed documents. The last bar ends at the limit (${fmtInt(s.threshold)}); past it a document is stored but not searchable.` : undefined}>
          {s ? (
            s.chunks.count === 0 ? <Empty>Nothing indexed yet.</Empty> : (
              <BarList
                rows={s.chunk_histogram.filter((b) => b.max !== -1 || b.count > 0).map((b) => ({ key: b.label, label: b.label, value: b.count }))}
                format={fmtInt}
              />
            )
          ) : <Empty>{loading ? "Loading…" : "Not loaded."}</Empty>}
        </Panel>
        <Panel title="File size" description="Stored PDFs, as uploaded.">
          {s ? (
            s.file_bytes.count === 0 ? <Empty>No stored PDFs.</Empty> : (
              <BarList rows={s.size_histogram.map((b) => ({ key: b.label, label: b.label, value: b.count }))} format={fmtInt} color="var(--viz-2)" />
            )
          ) : <Empty>{loading ? "Loading…" : "Not loaded."}</Empty>}
        </Panel>
      </Grid>

      <Panel flush title="Spread" description="Chunks count indexed documents; pages and file size count stored PDFs. 90% and 99% are the size that share of documents stays under.">
        {s ? (
          <SimpleTable
            head={[{ label: "Measure" }, { label: "Documents", num: true }, { label: "Mean", num: true }, { label: "Median", num: true }, { label: "90%", num: true }, { label: "99%", num: true }, { label: "Max", num: true }]}
            rows={[
              spreadRow({ label: "Chunks", d: s.chunks, format: num }),
              spreadRow({ label: "Pages", d: s.pages, format: num }),
              spreadRow({ label: "File size", d: s.file_bytes, format: fmtBytes }),
            ].filter((r): r is string[] => r !== null)}
          />
        ) : <Empty>{loading ? "Loading…" : "Not loaded."}</Empty>}
      </Panel>

      <Panel flush title="By account" description={s ? `The ${fmtInt(s.top_users.length)} accounts with the most chunks${sm && sm.users > s.top_users.length ? ` (of ${fmtInt(sm.users)})` : ""}. Mean and max are over indexed documents.` : undefined}>
        {s ? (
          <SimpleTable
            empty="No documents yet."
            limit={10}
            head={[
              { label: "Account" },
              { label: "Documents", num: true },
              { label: "With PDF", num: true },
              { label: "Chunks", num: true },
              { label: "Mean", num: true },
              { label: "Max", num: true },
              { label: "Not searchable", num: true },
              { label: "Over limit", num: true },
              { label: "Pages", num: true },
              { label: "Storage", num: true },
            ]}
            rows={s.top_users.map((u, i) => [
              <UserLink key={i} id={u.user_id} />,
              fmtInt(u.documents),
              fmtInt(u.with_pdf),
              fmtInt(u.chunks),
              u.mean_chunks > 0 ? num(u.mean_chunks) : "—",
              u.max_chunks > 0 ? fmtInt(u.max_chunks) : "—",
              u.not_embedded > 0 ? <Badge key={`n${i}`} tone={u.not_embedded > u.too_large ? "bad" : "warn"}>{fmtInt(u.not_embedded)}</Badge> : "0",
              fmtInt(u.too_large),
              fmtInt(u.pages),
              fmtBytes(u.bytes),
            ])}
          />
        ) : <Empty>{loading ? "Loading…" : "Not loaded."}</Empty>}
      </Panel>

      <Panel flush title="Largest indexed documents" description="By chunk count. A high chunks-per-page figure usually means dense small print, tables or an extraction that came out noisy.">
        {s ? <SimpleTable empty="Nothing indexed yet." head={docHead.filter((h) => h.label !== "State")} rows={s.largest_documents.map((d, i) => docRow(d, i, false))} limit={10} /> : <Empty>{loading ? "Loading…" : "Not loaded."}</Empty>}
      </Panel>
    </>
  );
}
