// Turns the raw results of a load test run into Markdown tables.
// Usage: node report.mjs <results directory>   (the output goes to stdout)
import { readFileSync, existsSync } from "node:fs";
import { join } from "node:path";

const dir = process.argv[2];
const read = (name) => (existsSync(join(dir, name)) ? readFileSync(join(dir, name), "utf8") : "");
const json = (name) => JSON.parse(read(name) || "null");

const stages = read("stages.txt").trim().split(",").map((stage) => {
  const [duration, users] = stage.split(":");
  return { seconds: parseInt(duration) * (duration.endsWith("m") ? 60 : 1), users: Number(users) };
});

// Where each level holds, as seconds since the start of the run.
const holds = [];
let clock = 0;
stages.forEach((stage, i) => {
  if (i > 0 && stage.users === stages[i - 1].users) holds.push({ tier: stage.users, from: clock, to: clock + stage.seconds });
  clock += stage.seconds;
});
const tiers = [...new Set(holds.map((hold) => hold.tier))];

function table(header, rows) {
  const line = (cells) => "| " + cells.join(" | ") + " |";
  return [line(header), line(header.map(() => "---")), ...rows.map(line)].join("\n");
}

const ms = (value) => (value === undefined || Number.isNaN(value) ? "-" : value < 10 ? value.toFixed(1) : Math.round(value).toString());
const csv = (name) => {
  const [head, ...lines] = read(name).trim().split("\n");
  const names = head.split(",");
  return lines.map((line) => Object.fromEntries(line.split(",").map((cell, i) => [names[i], Number(cell)])));
};

const out = [];
out.push("## Run", "", "```", read("host.txt").trim(), "```", "", "Stages: `" + stages.map((s) => `${s.seconds}s:${s.users}`).join(",") + "`", "");
out.push("## Seeded data", "", "```", read("seed.log").trim(), "```", "");

const k6 = json("k6-rows.json");
if (k6) {
  const routes = [...new Set(k6.rows.map((row) => row.route))];
  const cell = (route, tier, field) => k6.rows.find((row) => row.route === route && row.tier === String(tier))?.[field];
  for (const [title, field] of [["p50", "p50"], ["p95", "p95"], ["p99", "p99"]]) {
    out.push(`## Latency ${title} in ms, per route and number of people`, "");
    out.push(table(["route", ...tiers.map(String)], routes.map((route) => [route, ...tiers.map((tier) => ms(cell(route, tier, field)))])), "");
  }
  for (const [title, field] of [["time to first byte (waiting) p50", "waitingP50"], ["time to first byte (waiting) p95", "waitingP95"], ["body delivery (receiving) p50", "receivingP50"], ["body delivery (receiving) p95", "receivingP95"]]) {
    out.push(`## ${title[0].toUpperCase() + title.slice(1)} in ms, per route and number of people`, "");
    out.push(table(["route", ...tiers.map(String)], routes.map((route) => [route, ...tiers.map((tier) => ms(cell(route, tier, field)))])), "");
  }
  out.push("## Requests per route and number of people", "");
  out.push(table(["route", ...tiers.map(String)], routes.map((route) => [route, ...tiers.map((tier) => String(cell(route, tier, "count") ?? "-"))])), "");
  const failing = routes.filter((route) => tiers.some((tier) => cell(route, tier, "failed") > 0));
  out.push("## Failed in percent: the larger of the failed HTTP requests and the failed MCP tool calls of a route (routes without failures are left out)", "");
  out.push(failing.length === 0 ? "None." : table(["route", ...tiers.map(String)], failing.map((route) => [route, ...tiers.map((tier) => ((cell(route, tier, "failed") ?? 0) * 100).toFixed(2))])), "");
  out.push("## Per number of people", "");
  out.push(table(["people", "requests", "requests/s", "failed %", "worst route p95 (ms)"], tiers.map((tier) => {
    const rows = k6.rows.filter((row) => row.tier === String(tier));
    const count = rows.reduce((sum, row) => sum + row.count, 0);
    const seconds = holds.filter((hold) => hold.tier === tier).reduce((sum, hold) => sum + hold.to - hold.from, 0);
    const failed = rows.reduce((sum, row) => sum + row.failed * row.count, 0);
    const worst = rows.reduce((best, row) => (row.p95 > best.p95 ? row : best), { p95: 0, route: "-" });
    return [String(tier), String(count), (count / seconds).toFixed(1), ((100 * failed) / count).toFixed(2), `${ms(worst.p95)} (${worst.route})`];
  })), "");
}

const samples = csv("samples.csv");
if (samples.length > 0) {
  out.push("## Resources per number of people (samples every 10 s; CPU in percent of one core)", "");
  const rows = tiers.map((tier) => {
    const inTier = samples.filter((sample) => holds.some((hold) => hold.tier === tier && sample.second >= hold.from && sample.second < hold.to));
    const column = (name) => inTier.map((sample) => sample[name]).filter((value) => !Number.isNaN(value));
    const mean = (name) => column(name).reduce((a, b) => a + b, 0) / Math.max(1, column(name).length);
    const max = (name) => (column(name).length > 0 ? Math.max(...column(name)) : NaN);
    const waits = column("pool_waits").length > 0 ? max("pool_waits") - Math.min(...column("pool_waits")) : NaN;
    const waitSeconds = column("pool_wait_seconds").length > 0 ? max("pool_wait_seconds") - Math.min(...column("pool_wait_seconds")) : NaN;
    return [
      String(tier), `${mean("server_cpu").toFixed(0)} / ${max("server_cpu").toFixed(0)}`, `${max("server_mem_mb").toFixed(0)}`,
      `${mean("postgres_cpu").toFixed(0)} / ${max("postgres_cpu").toFixed(0)}`, `${max("postgres_mem_mb").toFixed(0)}`,
      `${max("pg_connections")} / ${max("pg_active")}`, `${max("pool_acquired")} of ${max("pool_max")}`, `${waits} (${waitSeconds.toFixed(1)} s)`,
      String(max("in_flight")), String(max("streams")), String(max("goroutines")), `${mean("load1").toFixed(1)}`,
    ];
  });
  out.push(table(["people", "server CPU mean / max", "server MB max", "postgres CPU mean / max", "postgres MB max", "pg connections / active max", "pool acquired max", "pool waits (seconds waited)", "in flight max", "streams max", "goroutines max", "host load1"], rows), "");
}

const sse = json("sse-summary.json");
if (sse) {
  out.push("## Event streams", "");
  out.push("```", JSON.stringify(sse, null, 1), "```", "");
}

const csvRows = (name) => {
  const text = read(name).trim();
  if (!text) return [];
  // Queries have no embedded newlines (the SQL collapses white space) but may contain commas and quotes.
  return text.split("\n").slice(1).map((line) => {
    const cells = [];
    let rest = line;
    while (rest.length > 0) {
      if (rest[0] === '"') {
        let end = 1;
        while (end < rest.length && !(rest[end] === '"' && rest[end + 1] !== '"')) end += rest[end] === '"' ? 2 : 1;
        cells.push(rest.slice(1, end).replaceAll('""', '"'));
        rest = rest.slice(end + 2);
      } else {
        const comma = rest.indexOf(",");
        cells.push(comma < 0 ? rest : rest.slice(0, comma));
        rest = comma < 0 ? "" : rest.slice(comma + 1);
      }
    }
    return cells;
  });
};
const clip = (query) => "`" + query.replaceAll("|", "\\|").replaceAll("`", "'").slice(0, 200) + "`";
out.push("## Postgres: statements by total time", "");
out.push(table(["total ms", "calls", "mean ms", "max ms", "rows", "query"], csvRows("pg-by-total-time.csv").slice(0, 15).map((row) => [...row.slice(0, 5), clip(row[5])])), "");
out.push("## Postgres: statements by mean time (at least 50 calls)", "");
out.push(table(["mean ms", "calls", "max ms", "total ms", "rows", "query"], csvRows("pg-by-mean-time.csv").slice(0, 15).map((row) => [...row.slice(0, 5), clip(row[5])])), "");
out.push("Server log lines with an error or panic: " + (read("server-error-lines.txt").trim() || "0"), "");
console.log(out.join("\n"));
