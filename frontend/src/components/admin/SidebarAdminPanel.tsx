import { NavLink } from "react-router-dom";
import { preloadOnIntent } from "../../lib/routeChunks";
import { AdminConsole } from "../../lib/routeChunks";
import { adminNav } from "./adminNav";
import type { Attention } from "./types";

/**
 * The admin console's navigation, as the sidebar's panel. Uses the same row
 * component as the collection tree and the discovery panel.
 */
export default function SidebarAdminPanel({ attention, onPick }: { attention: Attention; onPick?: () => void }) {
  return (
    <nav className="sidebar-panel__body ctree ctree--sidebar" aria-label="Admin sections">
      {adminNav().map((group) => (
        <div key={group.label} className="sidebar-admin__group">
          <div className="ctree__head">
            <span className="ctree__head-label">{group.label}</span>
          </div>
          <div className="ctree__shelves">
            {group.items.map((item) => {
              const count = item.badge ? item.badge(attention) : 0;
              const label = count > 0 && item.badgeLabel ? item.badgeLabel(count) : undefined;
              return (
                <NavLink
                  key={item.to}
                  to={item.to}
                  end={item.end}
                  {...preloadOnIntent(AdminConsole)}
                  onClick={onPick}
                  className={({ isActive }) =>
                    `ctree__row ctree__row--button ctree__row--shelf${isActive ? " ctree__row--active" : ""}`
                  }
                >
                  <span className="ctree__twisty-spacer" aria-hidden="true" />
                  <span className="ctree__icon">{item.icon}</span>
                  <span className="ctree__label">{item.label}</span>
                  {count > 0 ? (
                    <span className="ctree__count ctree__count--alert" aria-label={label} title={label}>
                      {count}
                    </span>
                  ) : (
                    <span className="ctree__count ctree__count--zero" aria-hidden="true">0</span>
                  )}
                </NavLink>
              );
            })}
          </div>
        </div>
      ))}
    </nav>
  );
}
