import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import type { AdminOverview } from "../types";

const BYTE_UNITS = ["B", "KB", "MB", "GB", "TB"];

function formatBytes(bytes: number): string {
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < BYTE_UNITS.length - 1) {
    value /= 1024;
    unit++;
  }
  return `${unit === 0 ? value : value.toFixed(1)} ${BYTE_UNITS[unit]}`;
}

function formatUptime(seconds: number): string {
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days > 0) return `${days} d ${hours} h`;
  if (hours > 0) return `${hours} h ${minutes} min`;
  return `${minutes} min`;
}

function buildLabel(version: string, commit: string) {
  if (!version || version === "dev" || version === "unknown") return "Development build";
  return commit === "unknown" ? version : `${version} (commit ${commit.slice(0, 7)})`;
}

/** A few numbers about the instance; Prometheus gets more from /metrics. */
export function OverviewTab() {
  const [overview, setOverview] = useState<AdminOverview | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    api.get<AdminOverview>("/admin/overview").then(setOverview, (e) => setError(errorMessage(e)));
  }, []);

  if (!overview) return error ? <p className="form-error">{error}</p> : <p className="page-message">Loading…</p>;
  const rows: [string, string][] = [
    ["People", `${overview.active_users} active, ${overview.deactivated_users} deactivated`],
    ["Boards", String(overview.boards)],
    ["Cards", String(overview.cards)],
    ["Files stored", formatBytes(overview.file_bytes)],
    ["Database size", formatBytes(overview.database_bytes)],
    ["Uptime", formatUptime(overview.uptime_seconds)],
    ["Version", buildLabel(overview.version, overview.commit)],
  ];
  return (
    <section className="admin-section">
      <h2>Overview</h2>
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
