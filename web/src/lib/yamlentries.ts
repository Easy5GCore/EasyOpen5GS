// Entries of YAML lists of mappings in the settings form
// (components/config/SettingsView).
//
// The server reads a list of mappings as one setting per key with the list
// index in its path: yaml:upf.session[0].subnet, yaml:upf.session[0].dnn,
// yaml:upf.session[1].subnet... The form shows the settings of one entry
// together, as one group per entry. Lists of plain values (cpu_affinity[0])
// have no key below the index and stay single rows.

/** What the grouping reads of a row. */
export interface EntryRow {
  key: string;
  /** The value, when the row has one (a set row); used to name the entry. */
  value?: string;
}

/** One entry of a list of mappings: upf.session[1] and the rows inside it. */
export interface Entry<R> {
  type: "entry";
  /** Path of the entry without the "yaml:" prefix: upf.session[1]. */
  path: string;
  /** Path of the list: upf.session. */
  list: string;
  index: number;
  /** Label of the entry: its dnn, name... or "session 2". */
  title: string;
  rows: R[];
}

export type Item<R> = { type: "row"; row: R } | Entry<R>;

const entryRe = /^(.*?)\[(\d+)\]\./;

/** The entry path a settings key belongs to ("yaml:upf.session[1].dnn" ->
 * "upf.session[1]"), or undefined for a key outside a list of mappings
 * (including list values such as cpu_affinity[0]). */
export function entryOfKey(key: string): { path: string; list: string; index: number } | undefined {
  const p = key.slice(key.indexOf(":") + 1).replace(/#\d+$/, "");
  const m = entryRe.exec(p);
  if (!m) return undefined;
  return { path: `${m[1]}[${m[2]}]`, list: m[1], index: Number(m[2]) };
}

/** The key's path below its entry: upf.session[1].pdn[0].x -> pdn[0].x. */
export function keyInEntry(key: string, path: string): string {
  const p = key.slice(key.indexOf(":") + 1).replace(/#\d+$/, "");
  return p.startsWith(path + ".") ? p.slice(path.length + 1) : p;
}

/** Keys whose value names an entry best, in order. */
const nameKeys = ["dnn", "name", "id", "address", "subnet", "addr", "dev"];

function entryTitle(list: string, index: number, rows: EntryRow[], path: string): string {
  for (const k of nameKeys) {
    const r = rows.find((x) => keyInEntry(x.key, path) === k && x.value);
    if (r?.value) return r.value;
  }
  const last = list.slice(list.lastIndexOf(".") + 1);
  return `${last} ${index + 1}`;
}

/** Groups rows (in their order) into entries: the rows of one list entry
 * become one Entry at the place of its first row. Every input row appears
 * exactly once, so flattening the result gives the input back. */
export function groupEntries<R>(rows: R[], keyOf: (r: R) => EntryRow): Item<R>[] {
  const items: Item<R>[] = [];
  const at = new Map<string, Entry<R>>();
  for (const r of rows) {
    const e = entryOfKey(keyOf(r).key);
    if (!e) {
      items.push({ type: "row", row: r });
      continue;
    }
    let en = at.get(e.path);
    if (!en) {
      en = { type: "entry", path: e.path, list: e.list, index: e.index, title: "", rows: [] };
      at.set(e.path, en);
      items.push(en);
    }
    en.rows.push(r);
  }
  for (const en of at.values()) en.title = entryTitle(en.list, en.index, en.rows.map(keyOf), en.path);
  return items;
}

/** The rows of items in order (the inverse of groupEntries). */
export function flattenItems<R>(items: Item<R>[]): R[] {
  return items.flatMap((i) => (i.type === "row" ? [i.row] : i.rows));
}

/** The field names of the entries of a list, from the entry that has the
 * most of them: what a new entry starts with. */
export function entryFields(keys: string[], list: string): string[] {
  const per = new Map<number, string[]>();
  for (const k of keys) {
    const e = entryOfKey(k);
    if (!e || e.list !== list) continue;
    const f = keyInEntry(k, e.path);
    if (f.includes("[") || f.includes(".")) continue; // nested: not a field to type
    per.set(e.index, [...(per.get(e.index) ?? []), f]);
  }
  let best: string[] = [];
  for (const f of per.values()) if (f.length > best.length) best = f;
  return best;
}

/** The index a new entry of the list takes. */
export function nextEntryIndex(keys: string[], list: string): number {
  let n = -1;
  for (const k of keys) {
    const e = entryOfKey(k);
    if (e && e.list === list) n = Math.max(n, e.index);
  }
  return n + 1;
}

/** The changes that add an entry: one created key per filled field, in the
 * given order. Empty values are left out. */
export function addEntryChanges(
  list: string,
  index: number,
  fields: { name: string; value: string }[],
  typeOf: (v: string) => string,
) {
  return fields
    .filter((f) => f.value.trim() !== "")
    .map((f) => ({
      key: `yaml:${list}[${index}].${f.name}`,
      value: f.value.trim(),
      enabled: true,
      create: true,
      kind: "yaml",
      section: `${list}[${index}]`,
      name: f.name,
      type: typeOf(f.value.trim()),
    }));
}

/** The change that removes an entry (cfgformat.KindRemoveEntry). */
export function removeEntryChange(path: string) {
  return { key: `yaml:${path}`, value: "", enabled: false, kind: "remove-entry" };
}
