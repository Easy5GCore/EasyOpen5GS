import assert from "node:assert/strict";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

// Nothing status-like may poll slower than 5 s: a status query is a
// useLiveQuery (lib/live.ts) or a useQuery with refetchInterval <= 5000.
// A slower interval is allowed only for something that is not status, and
// is listed here with its reason.
const ALLOWED: { file: string; ms: number; why: string }[] = [
  { file: "components/subscribers/useDeviceNames.ts", ms: 30000, why: "device-name catalogue (reference data, changes when the catalogue is edited)" },
  { file: "components/ha/shared.tsx", ms: 10000, why: "HA settings form (configuration, not status)" },
  { file: "components/system/OSUpdates.tsx", ms: 300000, why: "available OS updates: a package-index check, not a live state" },
  { file: "routes/network/routing/dialogs.tsx", ms: 60000, why: "routing settings form (configuration)" },
  { file: "routes/subscribers.tsx", ms: 30000, why: "list-filter facets (counts of DNNs and slices in the subscriber data)" },
];

function walk(dir: string, out: string[] = []): string[] {
  for (const n of readdirSync(dir)) {
    const p = join(dir, n);
    if (statSync(p).isDirectory()) walk(p, out);
    else if (/\.(ts|tsx)$/.test(n) && !/\.test\./.test(n)) out.push(p);
  }
  return out;
}

const SRC = fileURLToPath(new URL("..", import.meta.url));

/** slow returns every refetchInterval value above 5000 ms in the source. */
function slow(): { file: string; ms: number }[] {
  const found: { file: string; ms: number }[] = [];
  for (const f of walk(SRC)) {
    const text = readFileSync(f, "utf8");
    const lines = text.split("\n");
    lines.forEach((l, i) => {
      const at = l.indexOf("refetchInterval:");
      if (at < 0) return;
      // the value may continue on the next two lines (arrow functions)
      const chunk = [l.slice(at), lines[i + 1] ?? "", lines[i + 2] ?? ""].join(" ").split(/,\s*\n|\}\)/)[0];
      for (const m of chunk.matchAll(/\b(\d[\d_]*)\b/g)) {
        const ms = Number(m[1].replace(/_/g, ""));
        if (ms > 5000) found.push({ file: relative(SRC, f), ms });
      }
    });
  }
  return found;
}

test("no status query polls slower than 5 s", () => {
  const bad = slow().filter((s) => !ALLOWED.some((a) => a.file === s.file && a.ms === s.ms));
  assert.deepEqual(bad, [], "a refetchInterval above 5000 must be a live query or listed in ALLOWED with its reason");
});

test("every allowed slow interval still exists (the list does not rot)", () => {
  const found = slow();
  for (const a of ALLOWED) {
    assert.ok(found.some((s) => s.file === a.file && s.ms === a.ms), `${a.file} ${a.ms} is no longer slow: remove it from ALLOWED`);
    assert.ok(a.why.length > 10);
  }
});
