// Run: npm --prefix web test.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import {
  addEntryChanges,
  entryFields,
  entryOfKey,
  flattenItems,
  groupEntries,
  keyInEntry,
  nextEntryIndex,
  removeEntryChange,
} from "./yamlentries.ts";

type R = { key: string; value?: string };
const rows = (kv: [string, string][]): R[] => kv.map(([key, value]) => ({ key, value }));
const id = (r: R) => r;

const upf = rows([
  ["yaml:upf.pfcp.server[0].address", "192.0.2.10"],
  ["yaml:upf.gtpu.server[0].address", "192.0.2.10"],
  ["yaml:upf.session[0].subnet", "192.0.2.0/24"],
  ["yaml:upf.session[0].gateway", "192.0.2.1"],
  ["yaml:upf.session[0].dnn", "internet"],
  ["yaml:upf.session[0].dev", "ogstun"],
  ["yaml:upf.session[1].subnet", "198.51.100.0/24"],
  ["yaml:upf.session[1].gateway", "198.51.100.1"],
  ["yaml:upf.session[1].dnn", "ims"],
  ["yaml:upf.session[1].dev", "ogstun"],
  ["yaml:upf.metrics.server[0].address", "192.0.2.10"],
  ["yaml:upf.cpu_affinity[0]", "4"],
  ["yaml:upf.cpu_affinity[1]", "5"],
  ["yaml:upf.max#1", "1"],
]);

test("each list entry is one group, named by its dnn", () => {
  const items = groupEntries(upf, id);
  const entries = items.filter((i) => i.type === "entry");
  const sess = entries.filter((e) => e.list === "upf.session");
  assert.equal(sess.length, 2);
  assert.deepEqual(sess.map((e) => e.title), ["internet", "ims"]);
  assert.deepEqual(sess.map((e) => e.rows.length), [4, 4]);
  assert.deepEqual(sess[0].rows.map((r) => keyInEntry(r.key, sess[0].path)), ["subnet", "gateway", "dnn", "dev"]);
  // server lists of mappings group too, one entry each, named by address
  assert.deepEqual(entries.filter((e) => e.list.endsWith(".server")).map((e) => e.path), [
    "upf.pfcp.server[0]",
    "upf.gtpu.server[0]",
    "upf.metrics.server[0]",
  ]);
});

test("lists of plain values and other keys stay single rows", () => {
  const items = groupEntries(upf, id);
  const single = items.filter((i) => i.type === "row").map((i) => (i as { row: R }).row.key);
  assert.deepEqual(single, ["yaml:upf.cpu_affinity[0]", "yaml:upf.cpu_affinity[1]", "yaml:upf.max#1"]);
  assert.equal(entryOfKey("yaml:upf.cpu_affinity[0]"), undefined);
  assert.equal(entryOfKey("yaml:upf.session[].dnn"), undefined); // catalog form: not an entry
});

test("entries without a name key are labelled by list and position", () => {
  const items = groupEntries(rows([["yaml:smf.session[2].foo", "x"], ["yaml:smf.session[2].bar", "y"]]), id);
  assert.equal((items[0] as { title: string }).title, "session 3");
});

test("grouping keeps every row once, in order: rendering then saving changes nothing", () => {
  assert.deepEqual(flattenItems(groupEntries(upf, id)), upf);
  // a row's save change is its own key/value, unchanged by the grouping
  for (const r of flattenItems(groupEntries(upf, id))) {
    const e = entryOfKey(r.key);
    if (e) assert.equal(`yaml:${e.path}.${keyInEntry(r.key, e.path)}`, r.key.replace(/#\d+$/, ""));
  }
});

test("editing inside a group changes the key of the field, not the entry", () => {
  const items = groupEntries(upf, id);
  const sess = items.find((i) => i.type === "entry" && i.path === "upf.session[1]");
  assert.ok(sess && sess.type === "entry");
  const dnn = sess.rows.find((r) => keyInEntry(r.key, sess.path) === "dnn")!;
  assert.equal(dnn.key, "yaml:upf.session[1].dnn"); // the key onChange gets
});

test("add an entry: next index, fields of the existing entries, one create per filled field", () => {
  const keys = upf.map((r) => r.key);
  assert.equal(nextEntryIndex(keys, "upf.session"), 2);
  assert.equal(nextEntryIndex(keys, "upf.nothing"), 0);
  assert.deepEqual(entryFields(keys, "upf.session"), ["subnet", "gateway", "dnn", "dev"]);
  const ch = addEntryChanges(
    "upf.session",
    2,
    [
      { name: "subnet", value: "203.0.113.0/24" },
      { name: "gateway", value: "" },
      { name: "dnn", value: " voice " },
    ],
    (v) => (/^\d+$/.test(v) ? "int" : "string"),
  );
  assert.deepEqual(
    ch.map((c) => [c.key, c.value, c.create]),
    [
      ["yaml:upf.session[2].subnet", "203.0.113.0/24", true],
      ["yaml:upf.session[2].dnn", "voice", true],
    ],
  );
});

test("remove an entry sends one remove-entry change for its path", () => {
  assert.deepEqual(removeEntryChange("upf.session[1]"), {
    key: "yaml:upf.session[1]",
    value: "",
    enabled: false,
    kind: "remove-entry",
  });
});

// The Basic (settings) view of every NF, from the keys the server reads out
// of each generated config (regenerate: UPDATE_WEB_FIXTURE=1 go test ./internal/cfgformat).
const fixture: Record<string, string[]> = JSON.parse(
  readFileSync(new URL("./testdata/nf-settings.json", import.meta.url), "utf8"),
);

test("every NF's Basic view groups each list of maps, one group per entry", () => {
  const nfs = Object.keys(fixture).sort();
  for (const nf of ["amf", "ausf", "bsf", "hss", "mme", "nrf", "nssf", "pcf", "pcrf", "scp", "sgwc", "sgwu", "smf", "udm", "udr", "upf"]) {
    assert.ok(nfs.includes(nf), `${nf} missing from the fixture`);
  }
  let entries = 0;
  for (const nf of nfs) {
    const items = groupEntries(fixture[nf].map((key) => ({ key })), id);
    // nothing lost or reordered
    assert.deepEqual(flattenItems(items).map((r) => r.key), fixture[nf], nf);
    // no key of a list-of-maps entry is left as a flat row
    for (const it of items) {
      if (it.type === "row") assert.equal(entryOfKey(it.row.key), undefined, `${nf}: ${it.row.key} is flattened`);
      else {
        entries++;
        assert.ok(it.rows.length > 0);
        for (const r of it.rows) assert.ok(r.key.includes(`${it.path}.`), `${nf}: ${r.key} outside ${it.path}`);
      }
    }
    // one entry per distinct path
    const paths = items.filter((i) => i.type === "entry").map((i) => (i as { path: string }).path);
    assert.equal(new Set(paths).size, paths.length, nf);
  }
  assert.ok(entries >= nfs.length, "lists of maps were expected in the NF configs");
});

test("the settings view groups YAML rows through groupEntries", () => {
  const src = readFileSync(new URL("../components/config/SettingsView.tsx", import.meta.url), "utf8");
  assert.match(src, /g\.kind === "yaml" \? groupEntries\(/);
});
