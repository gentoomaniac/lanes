import { BUILD_MISMATCH_WARNING, buildLabel, buildsDiffer } from "../buildInfo";
import { formatBytes } from "../formatBytes";
import type { AdminOverview } from "../types";
import { useLoad } from "../useLoad";
import { webBuild } from "../webBuild";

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
    ["Boards", String(overview.boards)],
    ["Cards", String(overview.cards)],
    ["Files stored", formatBytes(overview.file_bytes)],
    ["Database size", formatBytes(overview.database_bytes)],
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
