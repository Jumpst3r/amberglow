import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { useAdminData } from "./useAdminData";
import { usePageView } from "./usePageView";
import AdminChunks from "./AdminChunks";
import { Coverage, Empty, ErrorBanner, Grid, Kpi, LastUpdated, PageHeader, Panel, RefreshButton, Segmented } from "./ui";
import { STATUS } from "./chartTokens";
import { fmtInt, fmtShare, plural } from "./format";
import type { DashboardStats, MetadataStats } from "./types";

const VIEWS = ["metadata", "storage"] as const;

/** The state of everyone's papers: their records, and their search index. */
export default function AdminLibraryHealth() {
  const [view, setView] = usePageView(VIEWS);
  const switcher = (
    <Segmented
      label="View"
      value={view}
      onChange={setView}
      options={[{ value: "metadata", label: "Metadata" }, { value: "storage", label: "Indexing & storage" }]}
    />
  );
  return view === "storage" ? <AdminChunks switcher={switcher} /> : <MetadataHealth switcher={switcher} />;
}

function MetadataHealth({ switcher }: { switcher: ReactNode }) {
  const meta = useAdminData<MetadataStats>("/api/admin/metadata-stats");
  const stats = useAdminData<DashboardStats>("/api/admin/stats");

  const m = meta.data;
  const minRefs = m?.min_references || 5;

  const reload = () => {
    meta.reload();
    stats.reload();
  };

  return (
    <>
      <PageHeader
        title="Library health"
        description="How complete the bibliographic records are, across everyone’s research papers. Only counts: which papers people keep is their own business."
        actions={
          <div className="admin-toolbar">
            {switcher}
            <LastUpdated at={meta.updatedAt} />
            <RefreshButton onClick={reload} loading={meta.loading || stats.loading} />
            <Link to="/console/maintenance" className="admin-btn admin-btn--sm">
              Open maintenance
            </Link>
          </div>
        }
      />
      {(meta.error || stats.error) && <ErrorBanner message={(meta.error || stats.error)!} onRetry={reload} />}

      <Grid cols={4}>
        <Kpi label="Research papers" loading={meta.loading && !m} value={fmtInt(m?.total)} foot="documents classed as papers" />
        <Kpi
          label="Complete metadata"
          loading={meta.loading && !m}
          value={m && m.total > 0 ? fmtShare(m.complete_metadata, m.total) : "—"}
          foot="have a DBLP or Crossref record"
        />
        <Kpi
          label="Have a DOI"
          loading={meta.loading && !m}
          value={m && m.total > 0 ? fmtShare(m.with_doi, m.total) : "—"}
          foot="needed to look up citations"
        />
        <Kpi
          label="No matching record"
          loading={stats.loading && !stats.data}
          value={fmtInt(stats.data?.missing_metadata_count)}
          title="No Crossref record, and no DBLP entry or only a @misc placeholder. These papers are cited with what was read off the PDF."
          foot="cited from the PDF alone; the next backfill looks again"
        />
      </Grid>

      <Panel title="Metadata coverage" description="Each bar runs from missing (left) to complete (right). The metadata backfill works through what is missing.">
        {!m ? (
          <Empty>{meta.loading ? "Loading…" : "Not loaded."}</Empty>
        ) : m.total === 0 ? (
          <Empty>No research papers yet.</Empty>
        ) : (
          <>
            <Coverage
              label="Bibliographic entry"
              note={`${plural(m.total, "paper")}`}
              segments={[
                { label: "No DOI", value: m.no_doi, color: STATUS.bad, hint: "No DOI yet. The backfill’s title search looks these up on Crossref and OpenAlex." },
                { label: "DOI, no record", value: m.incomplete_metadata, color: STATUS.warn, hint: "Has a DOI but neither a DBLP entry nor a Crossref record yet." },
                { label: "Complete", value: m.complete_metadata, color: STATUS.good, hint: "A DBLP entry or a Crossref record backs the citation." },
              ]}
            />
            <Coverage
              label="References (the paper’s own bibliography)"
              note={`${plural(m.with_doi, "paper")} with a DOI`}
              segments={[
                { label: "None stored", value: m.references_missing, color: STATUS.bad, hint: "Never fetched, or both indexes were unreachable." },
                { label: `Under ${minRefs}`, value: m.references_sparse, color: STATUS.warn, hint: `Fewer than ${minRefs}. Usually a fetch that ran while one index was down.` },
                { label: `${minRefs} or more`, value: m.references_complete, color: STATUS.good, hint: "Deep enough to look like the whole bibliography." },
              ]}
            />
            <Coverage
              label="Cited by"
              note={`${plural(m.with_doi, "paper")} with a DOI`}
              segments={[
                { label: "Not checked", value: m.cited_by_missing, color: STATUS.bad, hint: "The citation count was never fetched." },
                { label: "Count only", value: m.cited_by_partial, color: STATUS.warn, hint: "A count but no cached citing papers, so Discover can’t show them." },
                { label: "Complete", value: m.cited_by_complete, color: STATUS.good, hint: "Count and citing papers cached, including papers nobody cites yet." },
              ]}
            />
          </>
        )}
      </Panel>
    </>
  );
}
