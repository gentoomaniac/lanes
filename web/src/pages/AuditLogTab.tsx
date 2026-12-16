import { useCallback, useEffect, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import type { AdminUser, AuditEntry, AuditPage } from "../types";
import { UserFilter } from "./UserFilter";

const FILTER_DEBOUNCE_MS = 250;

/** The kind families of the server's audit log; a family ends with its dot. */
const KIND_FAMILIES: { value: string; label: string }[] = [
  { value: "auth.", label: "Logins and sessions" },
  { value: "account.", label: "Sign-ups" },
  { value: "password.", label: "Passwords" },
  { value: "token.", label: "API tokens" },
  { value: "bot.", label: "Bots" },
  { value: "oidc.", label: "Single sign-on links" },
  { value: "invite.", label: "Invites" },
  { value: "setting.", label: "Server settings" },
  { value: "user.", label: "User changes by admins" },
  { value: "board.", label: "Boards" },
  { value: "team.", label: "Teams" },
];

const TARGET_TYPES = ["user", "board", "team", "token", "invite", "setting"];

/** "{old, new}" pairs and secrets as the row shows them; everything else as compact JSON. */
function describeValue(value: unknown): string {
  if (value && typeof value === "object" && "old" in value && "new" in value) {
    const change = value as { old: unknown; new: unknown };
    return `${JSON.stringify(change.old)} → ${JSON.stringify(change.new)}`;
  }
  if (value && typeof value === "object" && "changed" in value) return "changed";
  return JSON.stringify(value);
}

/** The details of an entry on one line: a change of one value, or "name: value" pairs. */
function describeDetails(details: Record<string, unknown>): string {
  if ("old" in details && "new" in details) return describeValue(details);
  if ("changed" in details) return "changed";
  return Object.entries(details)
    .map(([name, value]) => `${name}: ${describeValue(value)}`)
    .join(", ");
}

/** What happened on the server, newest first: logins, admin actions and setting changes. */
export function AuditLogTab() {
  const [entries, setEntries] = useState<AuditEntry[]>([]);
  const [nextCursor, setNextCursor] = useState<string | null>(null);
  const [actor, setActor] = useState<AdminUser | null>(null);
  const [kind, setKind] = useState("");
  const [targetType, setTargetType] = useState("");
  const [targetId, setTargetId] = useState("");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [error, setError] = useState("");
  const [isLoading, setIsLoading] = useState(true);
  // Only the newest request may fill the table, or a slow answer to an older filter would win.
  const latestRequest = useRef(0);

  const load = useCallback(
    async (cursor: string | null) => {
      const request = ++latestRequest.current;
      const params = new URLSearchParams();
      if (actor) params.set("actor", actor.id);
      if (kind) params.set("kind", kind);
      if (targetType) params.set("target_type", targetType);
      if (targetId.trim()) params.set("target_id", targetId.trim());
      // The inputs are local times; the server wants an absolute time.
      if (from) params.set("from", new Date(from).toISOString());
      if (to) params.set("to", new Date(to).toISOString());
      if (cursor) params.set("cursor", cursor);
      setIsLoading(true);
      try {
        const page = await api.get<AuditPage>(`/admin/audit-log?${params}`);
        if (request !== latestRequest.current) return;
        setEntries((current) => (cursor ? [...current, ...page.entries] : page.entries));
        setNextCursor(page.next_cursor);
        setError("");
      } catch (e) {
        if (request === latestRequest.current) setError(errorMessage(e));
      } finally {
        if (request === latestRequest.current) setIsLoading(false);
      }
    },
    [actor, kind, targetType, targetId, from, to],
  );

  useEffect(() => {
    const timer = setTimeout(() => void load(null), FILTER_DEBOUNCE_MS);
    return () => clearTimeout(timer);
  }, [load]);

  return (
    <section className="admin-section admin-boards-section stack">
      <h2>Audit log</h2>
      <p className="hint">Security events, admin actions and every setting change, with the old and the new value. Secrets are never recorded.</p>
      <div className="invite-form board-filters">
        <label>
          Who
          <UserFilter value={actor} onChange={setActor} />
        </label>
        <label>
          What
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            <option value="">Everything</option>
            {KIND_FAMILIES.map((family) => (
              <option key={family.value} value={family.value}>
                {family.label}
              </option>
            ))}
          </select>
        </label>
        <label>
          Target
          <select value={targetType} onChange={(e) => setTargetType(e.target.value)}>
            <option value="">Any</option>
            {TARGET_TYPES.map((type) => (
              <option key={type} value={type}>
                {type}
              </option>
            ))}
          </select>
        </label>
        <label>
          Target id
          <input type="search" placeholder="An id or setting name" value={targetId} onChange={(e) => setTargetId(e.target.value)} />
        </label>
        <label>
          From
          <input type="datetime-local" value={from} onChange={(e) => setFrom(e.target.value)} />
        </label>
        <label>
          Until
          <input type="datetime-local" value={to} onChange={(e) => setTo(e.target.value)} />
        </label>
      </div>
      {error && <p className="form-error">{error}</p>}

      <table className="admin-boards admin-audit">
        <thead>
          <tr>
            <th>Time</th>
            <th>Who</th>
            <th>What</th>
            <th>Target</th>
            <th>Details</th>
          </tr>
        </thead>
        <tbody>
          {entries.map((entry) => (
            <tr key={entry.id}>
              <td data-label="Time">{new Date(entry.at).toLocaleString()}</td>
              <td data-label="Who">
                {entry.actor ? entry.actor.name : "Not logged in"}
                {entry.actor_kind !== "person" && entry.actor_kind !== "anonymous" && <span className="role-badge">{entry.actor_kind}</span>}
                <div className="hint">{entry.address}</div>
              </td>
              <td data-label="What">{entry.kind}</td>
              <td data-label="Target" className="audit-target">
                {entry.target_type && `${entry.target_type} ${entry.target_id}`}
              </td>
              <td data-label="Details" className="audit-details">
                {describeDetails(entry.details)}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {!isLoading && entries.length === 0 && <p className="hint">No entries match.</p>}
      {isLoading && <p className="hint">Loading…</p>}
      {nextCursor && !isLoading && (
        <button className="button" onClick={() => void load(nextCursor)}>
          Load more
        </button>
      )}
    </section>
  );
}
