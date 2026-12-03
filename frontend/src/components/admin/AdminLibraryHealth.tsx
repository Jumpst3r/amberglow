import { Link } from "react-router-dom";
import { useAdminData } from "./useAdminData";
import { Coverage, Empty, ErrorBanner, Grid, Kpi, PageHeader, Panel, RefreshButton } from "./ui";
import { STATUS } from "./chartTokens";
import { fmtInt, fmtPct } from "./format";
import type { DashboardStats, MetadataStats } from "./types";

export default function AdminLibraryHealth() {
  const meta = useAdminData<MetadataStats>("/api/admin/metadata-stats");
  const stats = useAdminData<DashboardStats>("/api/admin/stats");

  const m = meta.data;
  const minRefs = m?.min_references || 5;
  const missing = stats.data?.missing_metadata_count;
  const shared = stats.data?.shared_collection_count;

  const reload = () => {
    meta.reload();
    stats.reload();
  };

  return (
    <>
      <PageHeader
        title="Library health"
        description="How complete the bibliographic record of every research paper is, across all users."
        actions={
          <>
            <RefreshButton onClick={reload} loading={meta.loading || stats.loading} />
            <Link to="/console/maintenance" className="admin-btn admin-btn--sm admin-btn--primary">
              Run a backfill
            </Link>
          </>
        }
      />
      {meta.error && <ErrorBanner message={meta.error} onRetry={meta.reload} />}

      <Grid cols={4}>
        <Kpi label="Research papers" loading={meta.loading && !m} value={fmtInt(m?.total)} foot="documents classed as papers" />
        <Kpi
          label="Complete metadata"
          loading={meta.loading && !m}
          value={m && m.total > 0 ? fmtPct(m.complete_metadata / m.total) : "—"}
          foot={m ? `${fmtInt(m.complete_metadata)} papers with a full entry` : null}
        />
        <Kpi
          label="Have a DOI"
          loading={meta.loading && !m}
          value={m && m.total > 0 ? fmtPct(m.with_doi / m.total) : "—"}
          foot="needed for citation lookups"
        />
        <Kpi label="Shared collections" loading={stats.loading && !stats.data} value={fmtInt(shared)} foot="via link or accepted member" />
      </Grid>

      <Panel title="Metadata coverage" description="Each bar runs from missing (left) to complete (right). Hover a segment for what it means.">
        {!m ? (
          <Empty>{meta.loading ? "Loading…" : "No data"}</Empty>
        ) : m.total === 0 ? (
          <Empty>No research papers yet.</Empty>
        ) : (
          <>
            <Coverage
              label="Bibliographic entry"
              note={`${fmtInt(m.total)} papers`}
              segments={[
                { label: "No DOI", value: m.no_doi, color: STATUS.bad, hint: "No DOI yet. The backfill’s title search looks these up on Crossref and OpenAlex." },
                { label: "DOI, no record", value: m.incomplete_metadata, color: STATUS.warn, hint: "Has a DOI but neither a DBLP entry nor a Crossref record yet." },
                { label: "Complete", value: m.complete_metadata, color: STATUS.good, hint: "A DBLP entry or a Crossref record backs the citation." },
              ]}
            />
            <Coverage
              label="References (the paper’s own bibliography)"
              note={`${fmtInt(m.with_doi)} papers with a DOI`}
              segments={[
                { label: "None stored", value: m.references_missing, color: STATUS.bad, hint: "Never fetched, or both indexes were unreachable." },
                { label: `Under ${minRefs}`, value: m.references_sparse, color: STATUS.warn, hint: `Fewer than ${minRefs}. Usually a fetch that ran while one index was down.` },
                { label: `${minRefs} or more`, value: m.references_complete, color: STATUS.good, hint: "Deep enough to look like the whole bibliography." },
              ]}
            />
            <Coverage
              label="Cited by"
              note={`${fmtInt(m.with_doi)} papers with a DOI`}
              segments={[
                { label: "Not checked", value: m.cited_by_missing, color: STATUS.bad, hint: "The citation count was never fetched." },
                { label: "Count only", value: m.cited_by_partial, color: STATUS.warn, hint: "A count but no cached citing papers, so discovery can’t show them." },
                { label: "Complete", value: m.cited_by_complete, color: STATUS.good, hint: "Count and citing papers cached, including papers nobody cites yet." },
              ]}
            />
          </>
        )}
      </Panel>

      <Panel
        title="Papers without matching metadata"
        description="Research papers whose citation has nothing upstream behind it: no DBLP entry (or only a @misc placeholder) and no Crossref record. These cite with whatever was read off the PDF. The console shows only the count, because which papers people keep is their own business."
      >
        {stats.data ? (
          <p className="admin-note">
            {missing ? `${fmtInt(missing)} paper${missing === 1 ? "" : "s"} across all libraries. A backfill run looks them up again.` : "Every research paper has matching metadata."}
          </p>
        ) : (
          <Empty>{stats.loading ? "Loading…" : "No data"}</Empty>
        )}
      </Panel>
    </>
  );
}
