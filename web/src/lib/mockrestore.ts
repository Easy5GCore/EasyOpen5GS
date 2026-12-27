// Mock restore: what a restore would write, item by item (see
// components/backup/MockRestore.tsx). Pure helpers, no React.

export type ItemStatus = "added" | "removed" | "changed" | "unchanged" | "kept";

export interface MockItem {
  id: string;
  group: string;
  kind: string;
  name: string;
  status: string;
  diffable: boolean;
  summary: string;
}

/** The statuses a restore acts on: shown by default. */
export const ACTIVE: ReadonlySet<string> = new Set(["changed", "added", "removed"]);

/** Label and Badge tone of a status. added = in the backup only (a restore creates it), removed = on this host only (a restore deletes it). */
export const STATUS: Record<
  string,
  { label: string; tone: "ok" | "err" | "warn" | "neutral" | "info"; hint: string }
> = {
  added: { label: "Added", tone: "ok", hint: "In the backup, not on this host: a restore creates it" },
  removed: { label: "Removed", tone: "err", hint: "On this host, not in the backup: a restore deletes it" },
  changed: { label: "Changed", tone: "warn", hint: "Differs: a restore replaces it" },
  kept: { label: "Kept", tone: "info", hint: "A restore keeps this host's own" },
  unchanged: { label: "Unchanged", tone: "neutral", hint: "Identical: left alone" },
};

export function statusInfo(status: string) {
  return STATUS[status] ?? { label: status, tone: "neutral" as const, hint: "" };
}

/** counts tallies items per status. */
export function countByStatus(items: readonly MockItem[]): Record<string, number> {
  const out: Record<string, number> = { added: 0, removed: 0, changed: 0, kept: 0, unchanged: 0 };
  for (const it of items) out[it.status] = (out[it.status] ?? 0) + 1;
  return out;
}

/** visibleItems is every item with showAll, otherwise the ones a restore changes, adds or removes. Order is kept (the API sorts). */
export function visibleItems(items: readonly MockItem[], showAll: boolean): MockItem[] {
  return showAll ? [...items] : items.filter((i) => ACTIVE.has(i.status));
}

/** The header line over the table: "3 changed, 1 added, 12 unchanged". */
export function countsLine(items: readonly MockItem[]): string {
  const c = countByStatus(items);
  const parts = (["changed", "added", "removed", "kept", "unchanged"] as const)
    .filter((s) => c[s] > 0)
    .map((s) => `${c[s]} ${s}`);
  return parts.length ? parts.join(", ") : "Nothing to compare";
}

/** The notice over a diff: masked and truncated content, or a binary item. */
export function diffNotices(d: { masked: boolean; truncated: boolean; note: string }, diffable: boolean): string[] {
  const out: string[] = [];
  if (!diffable) out.push("Binary content is not shown, only its size and sha256.");
  if (d.masked) out.push("Secret values are replaced by «secret xxxxxxxx»: equal text means equal values, but the values never leave the host.");
  if (d.truncated) out.push("Only the first 1 MiB of each side is shown.");
  return out;
}
