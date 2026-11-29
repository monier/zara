#!/usr/bin/env bash
# Persistent Allure report server — REPORT ONLY, no API/Swagger.
#   /results : mounted allure-results (rebuilt by the e2e runner from the retained runs) — read.
#   /report  : generated report SERVED to clients (persisted on the host so trends survive restarts).
#
# Generation runs into a STAGING dir and is swapped into the served /report only when it succeeds
# AND produced an index.html — so a failed or partial generation can never blank the served report.
# Generation output is logged, never silently swallowed. Regenerates ONLY when the results change,
# so the trend gains one point per e2e run, not one per poll.
#
# History is carried forward so trends accumulate, but BOUNDED to E2E_ARTIFACTS_RETENTION_COUNT
# executions: history is a feedback loop (report history -> results history -> report history), so
# anything carried forward unconditionally survives every prune and grows without limit. See
# .agents/context/stacks/e2e.md "Artifact rotation".
set -eu

RESULTS=/results
REPORT=/report
STAGING=/tmp/allure-report
PORT="${PORT:-5050}"
INTERVAL="${CHECK_EVERY:-15}"
RETENTION="${E2E_ARTIFACTS_RETENTION_COUNT:-2}"

mkdir -p "$RESULTS" "$REPORT"

# Fingerprint the results, ignoring the history/ subdir we inject ourselves.
results_fingerprint() {
  find "$RESULTS" -path "$RESULTS/history" -prune -o -type f -printf '%p %s %T@\n' 2>/dev/null \
    | sort | md5sum | cut -d' ' -f1
}

# Bound the carried-forward history to the retention count:
#   * the *-trend.json files are arrays of one entry per execution -> keep the newest RETENTION-1
#     (this generate appends the current run, landing on exactly RETENTION);
#   * history.json maps historyId -> {items:[...]} -> drop ids absent from the current results
#     (dead tests otherwise linger forever) and cap each id's items the same way;
#   * cap each item's statusDetails. A failing assertion embeds its whole received value in the
#     message, so one assertion over a large payload (e.g. a log file) writes a multi-MB failure
#     message that history then carries forward forever. Truncate defensively — history needs the
#     status of a past run, never its full failure payload; the run folder keeps the real report.
prune_history() {
  [ -d "$RESULTS/history" ] || return 0
  RESULTS="$RESULTS" RETENTION="$RETENTION" node -e '
    const fs = require("fs"), path = require("path");
    const results = process.env.RESULTS, retention = Math.max(1, parseInt(process.env.RETENTION, 10) || 2);
    // Generating this report appends the CURRENT execution as one more trend point / history item,
    // so carry forward retention-1 to land on exactly `retention` executions in the served report.
    const keep = Math.max(0, retention - 1);
    const MAX_DETAIL = 4096; // bytes kept per statusDetails field
    const hist = path.join(results, "history");
    const readJson = (f) => { try { return JSON.parse(fs.readFileSync(f, "utf8")); } catch { return null; } };
    const clamp = (item) => {
      const d = item && item.statusDetails;
      if (!d) return item;
      for (const f of ["message", "trace"]) {
        if (typeof d[f] === "string" && d[f].length > MAX_DETAIL) {
          d[f] = d[f].slice(0, MAX_DETAIL) + "\n… truncated by the e2e retention policy …";
        }
      }
      return item;
    };

    // Trend files: newest entry first in Allure -> keep the leading `keep` entries.
    for (const f of ["history-trend.json", "duration-trend.json", "categories-trend.json", "retry-trend.json"]) {
      const p = path.join(hist, f);
      const data = readJson(p);
      if (Array.isArray(data) && data.length > keep) {
        fs.writeFileSync(p, JSON.stringify(data.slice(0, keep)));
        console.log(`  history: ${f} trimmed ${data.length} -> ${keep} (+1 for this run = ${retention})`);
      }
    }

    // history.json: keep only ids the current results still contain, capped to `keep` items each.
    const p = path.join(hist, "history.json");
    const data = readJson(p);
    if (data && typeof data === "object" && !Array.isArray(data)) {
      const live = new Set();
      for (const f of fs.readdirSync(results)) {
        if (!f.endsWith("-result.json")) continue;
        const r = readJson(path.join(results, f));
        if (r && r.historyId) live.add(r.historyId);
      }
      // With no readable results, keep the map as-is rather than wiping every trend.
      if (live.size > 0) {
        const before = Object.keys(data).length;
        const beforeBytes = JSON.stringify(data).length;
        const out = {};
        for (const [id, entry] of Object.entries(data)) {
          if (!live.has(id)) continue;
          if (entry && Array.isArray(entry.items)) {
            entry.items = entry.items.slice(0, keep).map(clamp);
          }
          out[id] = entry;
        }
        const payload = JSON.stringify(out);
        fs.writeFileSync(p, payload);
        console.log(`  history: history.json pruned ${before} -> ${Object.keys(out).length} test id(s), <=${keep} item(s) each (${beforeBytes} -> ${payload.length} bytes)`);
      }
    }
  ' 2>&1 || echo "WARN: history pruning failed; continuing with the history as-is" >&2
}

# Generate into STAGING and swap into the served REPORT only on success. The served dir is never
# --clean'd directly, so a failed generate keeps the last good report instead of blanking it.
generate() {
  # Carry the previous report's history into the results so Allure computes trends, then bound it.
  if [ -d "$REPORT/history" ]; then
    mkdir -p "$RESULTS/history"
    cp -a "$REPORT/history/." "$RESULTS/history/" 2>/dev/null || true
  fi
  prune_history
  rm -rf "$STAGING"
  if allure generate "$RESULTS" -o "$STAGING" --clean 2>&1 && [ -f "$STAGING/index.html" ]; then
    # Replace the served report from the known-good staging report (contents only — /report is a mount).
    find "$REPORT" -mindepth 1 -delete 2>/dev/null || true
    cp -r "$STAGING/." "$REPORT/"
  else
    echo "WARN: allure generate failed or produced no index.html; keeping current /report" >&2
  fi
  # Always present a valid index (empty-state) before any run exists, so the dashboard answers 200.
  [ -f "$REPORT/index.html" ] || printf '<!doctype html><meta charset="utf-8"><title>Allure</title><body style="font-family:sans-serif;padding:2rem"><h1>Allure report</h1><p>No e2e results yet. Run <code>make e2e-run</code>.</p></body>' > "$REPORT/index.html"
}

generate
last_fp="$(results_fingerprint)"

# Regenerate in the background only when the results actually change.
(
  while true; do
    sleep "$INTERVAL"
    cur_fp="$(results_fingerprint)"
    if [ "$cur_fp" != "$last_fp" ]; then
      generate
      last_fp="$cur_fp"
    fi
  done
) &

# Serve the generated static report — index.html at the root. No API, no Swagger.
cd "$REPORT"
exec python3 -m http.server "$PORT" --bind 0.0.0.0
