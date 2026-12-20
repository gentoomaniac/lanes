// Samples the load test's containers every 10 seconds until it is killed: CPU and memory of the
// server, Postgres and k6 (CPU is in percent of one core), the server's own view
// from /metrics (requests in flight, open streams, connection pool, goroutines, heap), and
// Postgres' connections. One CSV line per sample.
// Usage: node sample.mjs <run id> <base url> <metrics token> <csv file>
import { execFile } from "node:child_process";
import { appendFileSync, readFileSync, writeFileSync } from "node:fs";
import { loadavg } from "node:os";
import { promisify } from "node:util";

const run = promisify(execFile);
const [runId, baseUrl, token, csvFile] = process.argv.slice(2);
const started = Date.now();

const columns = [
  "second", "server_cpu", "server_mem_mb", "postgres_cpu", "postgres_mem_mb", "k6_cpu", "in_flight", "streams",
  "pool_acquired", "pool_idle", "pool_max", "pool_waits", "pool_wait_seconds", "goroutines", "heap_mb",
  "pg_connections", "pg_active", "pg_lock_waits", "load1",
];
writeFileSync(csvFile, columns.join(",") + "\n");

// podman stats --no-stream averages the CPU since the container started, so the CPU and memory
// come from the containers' cgroups instead; the difference of two readings is the interval's CPU.
const cgroups = {};
const lastCpu = {};

async function cgroupOf(role) {
  if (cgroups[role]) return cgroups[role];
  const { stdout } = await run("podman", ["inspect", `${runId}-${role}`, "--format", "{{.State.CgroupPath}}"]).catch(() => ({ stdout: "" }));
  const path = stdout.trim();
  if (path) cgroups[role] = "/sys/fs/cgroup" + path;
  return cgroups[role];
}

async function containerStats() {
  const stats = {};
  for (const role of ["server", "postgres", "k6"]) {
    const cgroup = await cgroupOf(role);
    if (!cgroup) continue;
    try {
      const usage = Number(/usage_usec (\d+)/.exec(readFileSync(`${cgroup}/cpu.stat`, "utf8"))[1]);
      const now = Date.now();
      const before = lastCpu[role];
      lastCpu[role] = { usage, now };
      stats[role] = {
        cpu: before ? (100 * (usage - before.usage)) / 1000 / (now - before.now) : NaN,
        memory: Number(readFileSync(`${cgroup}/memory.current`, "utf8")) / 1048576,
      };
    } catch {
      // The container is gone (k6 after its run).
    }
  }
  return stats;
}

async function serverMetrics() {
  const response = await fetch(`${baseUrl}/metrics`, { headers: { Authorization: `Bearer ${token}` }, signal: AbortSignal.timeout(5000) }).catch(() => null);
  const text = response?.ok ? await response.text() : "";
  const value = (series) => Number(new RegExp(`^${series.replace(/[{}"]/g, "\\$&")} (\\S+)$`, "m").exec(text)?.[1] ?? NaN);
  return {
    inFlight: value("lanes_http_requests_in_flight"),
    streams: value("lanes_event_streams_open"),
    acquired: value('lanes_db_pool_connections{state="acquired"}'),
    idle: value('lanes_db_pool_connections{state="idle"}'),
    max: value("lanes_db_pool_max_connections"),
    waits: value("lanes_db_pool_waits_total"),
    waitSeconds: value("lanes_db_pool_acquire_seconds_total"),
    goroutines: value("go_goroutines"),
    heapMb: value("go_memstats_heap_inuse_bytes") / 1048576,
  };
}

async function postgresConnections() {
  const query = "SELECT count(*), count(*) FILTER (WHERE state = 'active'), count(*) FILTER (WHERE wait_event_type = 'Lock') FROM pg_stat_activity WHERE datname = 'postgres'";
  const { stdout } = await run("podman", ["exec", `${runId}-postgres`, "psql", "-At", "-U", "postgres", "-c", query]).catch(() => ({ stdout: "" }));
  return stdout.trim().split("|").map(Number);
}

for (;;) {
  const [stats, metrics, connections] = await Promise.all([containerStats(), serverMetrics(), postgresConnections()]);
  const row = [
    Math.round((Date.now() - started) / 1000),
    stats.server?.cpu?.toFixed(1), stats.server?.memory?.toFixed(0), stats.postgres?.cpu?.toFixed(1), stats.postgres?.memory?.toFixed(0), stats.k6?.cpu?.toFixed(1),
    metrics.inFlight, metrics.streams, metrics.acquired, metrics.idle, metrics.max, metrics.waits, metrics.waitSeconds.toFixed(2),
    metrics.goroutines, metrics.heapMb.toFixed(0), ...connections, loadavg()[0].toFixed(2),
  ];
  appendFileSync(csvFile, row.join(",") + "\n");
  await new Promise((resolve) => setTimeout(resolve, 10000));
}
