import { BUILD_MISMATCH_WARNING, buildLabel, buildsDiffer } from "../buildInfo";
import { formatBytes } from "../formatBytes";
import type { AdminOverview } from "../types";
import { useLoad } from "../useLoad";
import { webBuild } from "../webBuild";
import { deliveriesText, loginsText } from "./overviewNumbers";

function formatUptime(seconds: number): string {
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days > 0) return `${days} d ${hours} h`;
  if (hours > 0) return `${hours} h ${minutes} min`;
  return `${minutes} min`;
}

/** A few numbers about the instance; Prometheus gets more from /metrics. */
export function OverviewTab() {
  const { data: overview, error } = useLoad<AdminOverview>("/admin/overview");

  if (!overview) return error ? <p className="form-error">{error}</p> : <p className="page-message">Loading…</p>;
  const rows: [string, string][] = [
    ["People", `${overview.active_users} active, ${overview.deactivated_users} deactivated`],
    ["Seen", `${overview.users_seen_7d} in 7 days, ${overview.users_seen_30d} in 30 days`],
    ["Boards", String(overview.boards)],
    ["Cards", String(overview.cards)],
    ["Files stored", formatBytes(overview.file_bytes)],
    ["Database size", formatBytes(overview.database_bytes)],
    ["Logins, 24 h", loginsText(overview.logins_succeeded.last_24h, overview.logins_failed.last_24h)],
    ["Logins, 7 days", loginsText(overview.logins_succeeded.last_7d, overview.logins_failed.last_7d)],
    ["Notifications", `${overview.notifications_created.last_24h} in 24 h, ${overview.notifications_created.last_7d} in 7 days`],
    ["Push, 24 h", deliveriesText(overview.push, "last_24h")],
    ["Push, 7 days", deliveriesText(overview.push, "last_7d")],
    ["Mail, 24 h", deliveriesText(overview.mail, "last_24h")],
    ["Mail, 7 days", deliveriesText(overview.mail, "last_7d")],
    ["Summary email, 24 h", deliveriesText(overview.summary, "last_24h")],
    ["Summary email, 7 days", deliveriesText(overview.summary, "last_7d")],
    ["Uptime", formatUptime(overview.uptime_seconds)],
    ["Server", buildLabel(overview)],
    ["Web app", buildLabel(webBuild)],
  ];
  return (
    <section className="admin-section">
      {buildsDiffer(overview, webBuild) && <p className="warning-note">{BUILD_MISMATCH_WARNING}</p>}
      <dl className="overview-list">
        {rows.map(([label, value]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
    </section>
  );
}
