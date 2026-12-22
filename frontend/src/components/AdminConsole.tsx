import { useEffect, useRef } from "react";
import { Routes, Route, Navigate, NavLink, useLocation } from "react-router-dom";
// Only the console uses these rules (every selector is .admin-*), so they
// load with its chunk instead of in every visitor's stylesheet.
import "../styles/17-admin-console.css";
import AdminOverview from "./admin/AdminOverview";
import AdminUsers from "./admin/AdminUsers";
import AdminLibraryHealth from "./admin/AdminLibraryHealth";
import AdminMaintenance from "./admin/AdminMaintenance";
import AdminTaxonomy from "./admin/AdminTaxonomy";
import AdminIngest from "./admin/AdminIngest";
import AdminAudit from "./admin/AdminAudit";
import AdminCommandPalette from "./admin/AdminCommandPalette";
import { adminNav, adminNavItemFor } from "./admin/adminNav";
import { hosted } from "../ext";
import { usePendingApprovals } from "../hooks/usePendingApprovals";
import { useMediaQuery, PHONE_QUERY } from "../hooks/useMediaQuery";

/**
 * The console's frame. On a desktop its navigation is the app sidebar's Admin
 * panel (see SidebarAdminPanel), so the page itself is just the section's
 * content under a one-line breadcrumb. A phone has no sidebar, so there the
 * same sections render as a scrolling tab strip.
 */
export default function AdminConsole() {
  const isPhone = useMediaQuery(PHONE_QUERY);
  // Only the phone tab strip shows the count here; on a desktop the sidebar
  // already polls it, so this hook stays inert rather than polling twice.
  const { attention } = usePendingApprovals(isPhone);
  const location = useLocation();
  const current = adminNavItemFor(location.pathname);
  const tabsRef = useRef<HTMLElement>(null);

  // On a phone the section strip scrolls sideways; keep the open section in
  // view, as a native tab bar does, rather than leaving it off-screen.
  useEffect(() => {
    if (!isPhone) return;
    const active = tabsRef.current?.querySelector<HTMLElement>(".admin-tab.active");
    active?.scrollIntoView({ block: "nearest", inline: "center", behavior: "smooth" });
    window.scrollTo({ top: 0 });
  }, [isPhone, location.pathname]);

  return (
    <main className="console-content-full">
      <div className="admin-console">
        {isPhone ? (
          <div className="admin-shell-header">
            <div className="admin-shell-title">
              <h1>Admin</h1>
            </div>
            <nav ref={tabsRef} className="admin-tabs" aria-label="Admin sections">
              {adminNav().map((group, gi) => (
                <span key={group.label} className="admin-tabs__group">
                  {gi > 0 && <span className="admin-tabs__sep" aria-hidden="true" />}
                  {group.items.map((t) => (
                    <NavLink key={t.to} to={t.to} end={t.end} className="admin-tab">
                      {t.label}
                      {t.badge && t.badge(attention) > 0 && (
                        <span className="admin-tab__count" aria-label={t.badgeLabel?.(t.badge(attention))}>
                          {t.badge(attention)}
                        </span>
                      )}
                    </NavLink>
                  ))}
                </span>
              ))}
            </nav>
          </div>
        ) : (
          current && (
            <nav className="admin-crumbs" aria-label="Breadcrumb">
              <span>Admin</span>
              <span aria-hidden="true">/</span>
              <span>{current.group.label}</span>
              <span aria-hidden="true">/</span>
              <span aria-current="page">{current.item.label}</span>
            </nav>
          )
        )}

        <AdminCommandPalette />

        <Routes>
          <Route index element={<AdminOverview />} />
          <Route path="users" element={<AdminUsers />} />
          <Route path="library-health" element={<AdminLibraryHealth />} />
          <Route path="chunks" element={<Navigate to="/console/library-health?view=storage" replace />} />
          <Route path="maintenance" element={<AdminMaintenance />} />
          <Route path="taxonomy" element={<AdminTaxonomy />} />
          <Route path="ingest" element={<AdminIngest />} />
          {/* The deployment's own pages (ext.tsx: adminPages). */}
          {(hosted.adminPages ?? []).map((p) => (
            <Route key={p.path} path={p.path} element={p.element} />
          ))}
          {/* Before retrieval became a view of the answer quality page. */}
          <Route path="rag-metrics" element={<Navigate to="/console/quality?view=retrieval&days=7" replace />} />
          <Route path="audit" element={<AdminAudit />} />
          <Route path="*" element={<Navigate to="/console" replace />} />
        </Routes>
      </div>
    </main>
  );
}
