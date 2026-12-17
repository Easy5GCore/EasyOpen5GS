// Run: npm --prefix web test. The structure the Advanced editor reads from
// YAML, BIND, freeDiameter and chrony files (breadcrumb, outline, context).
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  chronyLines,
  chronyOutline,
  confOutline,
  confPathAt,
  cursorContext,
  formatYamlPath,
  lineStarts,
  parseCatalogPath,
  planYamlInsert,
  positionAt,
  renderYamlPath,
  yamlIndentUnit,
  yamlLineTokens,
  yamlPathAt,
} from "./editorlang.ts";

const AMF = `amf:
  sbi:
    server:
      - address: 127.0.0.5
        port: 7777
  ngap:
    server:
      - address: 127.0.0.5
      - address: 10.0.0.1
        port: 38412
  guami:
    - plmn_id:
        mcc: 999
        mnc: 70
      amf_id:
        region: 2
        set: 1
  tai:
    - plmn_id:
        mcc: 999
`.split("\n");

const crumbs = (lines: string[], line: number, col?: number) => formatYamlPath(yamlPathAt(lines, line, col)).map((s) => s.label).join(" › ");

test("yaml line tokens: dashes and keys", () => {
  assert.deepEqual(yamlLineTokens("      - address: 127.0.0.5"), [
    { col: 6, kind: "dash" },
    { col: 8, kind: "key", key: "address", inline: true, block: false },
  ]);
  assert.deepEqual(yamlLineTokens("server:"), [{ col: 0, kind: "key", key: "server", inline: false, block: false }]);
  assert.equal(yamlLineTokens("  url: http://nrf:7777")[0].key, "url");
  assert.equal(yamlLineTokens("  addr: 2001:db8::1")[0].key, "addr");
  assert.deepEqual(yamlLineTokens("  - 2001:db8::1"), [{ col: 2, kind: "dash" }]);
  assert.deepEqual(yamlLineTokens("  # a comment: here"), []);
  assert.equal(yamlLineTokens('"quoted key": 1')[0].key, "quoted key");
  assert.equal(yamlLineTokens("text: |")[0].block, true);
  assert.equal(yamlLineTokens("defaults: &defaults")[0].inline, false);
});

test("yaml path: keys, sequence items and their indices", () => {
  assert.equal(crumbs(AMF, 9), "amf › ngap › server[1] › port");
  assert.equal(crumbs(AMF, 7), "amf › ngap › server[0] › address");
  assert.equal(crumbs(AMF, 12), "amf › guami[0] › plmn_id › mcc");
  assert.equal(crumbs(AMF, 16), "amf › guami[0] › amf_id › set");
  assert.equal(crumbs(AMF, 18), "amf › tai[0] › plmn_id");
  // The cursor on the dash stops at the item.
  assert.equal(crumbs(AMF, 8, 6), "amf › ngap › server[1]");
  // A blank line: the parents of a key typed at the cursor column.
  const lines = [...AMF.slice(0, 5), "    ", ...AMF.slice(5)];
  assert.equal(crumbs(lines, 5, 4), "amf › sbi");
  assert.equal(crumbs(lines, 5, 2), "amf");
});

test("yaml path: compact sequences, block scalars, documents", () => {
  const compact = ["server:", "- address: a", "- address: b", "  port: 1", "other: x"];
  assert.equal(crumbs(compact, 3), "server[1] › port");
  assert.equal(crumbs(compact, 4), "other");
  const block = ["a:", "  text: |", "    b: not a key", "  c: 1"];
  assert.equal(crumbs(block, 3), "a › c");
  assert.equal(crumbs(block, 2), "a › text");
  assert.equal(crumbs(["a: 1", "---", "b:", "  c: 2"], 3), "b › c");
  assert.equal(crumbs(["- x", "- y: 1"], 1), "[1] › y");
});

test("catalog paths parse into keys and items", () => {
  assert.deepEqual(parseCatalogPath("yaml:amf.ngap.server[].address"), [{ key: "amf" }, { key: "ngap" }, { key: "server" }, { item: true }, { key: "address" }]);
});

test("yaml insert: at the cursor, only the missing levels", () => {
  const lines = [...AMF.slice(0, 5), "  ", ...AMF.slice(5)];
  const plan = planYamlInsert(lines, 5, 2, parseCatalogPath("amf.metrics.server[].port"));
  assert.deepEqual(plan, { kind: "insert", line: 5, replace: true, indent: 2, toks: [{ key: "metrics" }, { key: "server" }, { item: true }, { key: "port" }] });
  assert.deepEqual(renderYamlPath(plan.kind === "insert" ? plan.toks : [], 2, { inline: "9090" }), ["  metrics:", "    server:", "      - port: 9090"]);
  // On "ngap:" the slot is its first child.
  const child = planYamlInsert(AMF, 5, 3, parseCatalogPath("amf.ngap.option.sctp_nodelay"));
  assert.deepEqual(child, { kind: "insert", line: 6, replace: false, indent: 4, toks: [{ key: "option" }, { key: "sctp_nodelay" }] });
  // Inside an item: a sibling of its keys.
  const sib = planYamlInsert(AMF, 9, 12, parseCatalogPath("amf.ngap.server[].dev"));
  assert.deepEqual(sib, { kind: "insert", line: 10, replace: false, indent: 8, toks: [{ key: "dev" }] });
});

test("yaml insert: reuses what the file has below the cursor (no second server:)", () => {
  const lines = [...AMF.slice(0, 6), "    ", ...AMF.slice(6)];
  assert.deepEqual(planYamlInsert(lines, 6, 4, parseCatalogPath("amf.ngap.server[].option.sctp_nodelay")), {
    kind: "insert",
    line: 11,
    replace: false,
    indent: 8,
    toks: [{ key: "option" }, { key: "sctp_nodelay" }],
  });
});

test("yaml insert: elsewhere goes under the deepest parent, or jumps to the key", () => {
  // Cursor in amf.sbi; amf.guami[].amf_id exists: append to its block.
  const plan = planYamlInsert(AMF, 4, 8, parseCatalogPath("amf.guami[].amf_id.pointer"));
  assert.deepEqual(plan, { kind: "insert", line: 17, replace: false, indent: 8, toks: [{ key: "pointer" }] });
  assert.deepEqual(planYamlInsert(AMF, 4, 8, parseCatalogPath("amf.ngap.server[].port")), { kind: "existing", line: 9, col: 8 });
  // Nothing of the path: the end of the file.
  assert.deepEqual(planYamlInsert(AMF, 4, 8, parseCatalogPath("logger.level")), {
    kind: "insert",
    line: 20,
    replace: false,
    indent: 0,
    toks: [{ key: "logger" }, { key: "level" }],
  });
  assert.equal(yamlIndentUnit(AMF), 2);
  assert.equal(yamlIndentUnit(["a:", "    b: 1"]), 4);
});

test("yaml render: lists of mappings, scalar lists, blocks", () => {
  assert.deepEqual(renderYamlPath([{ key: "server" }, { item: true }, { key: "address" }], 4, { inline: "x" }), ["    server:", "      - address: x"]);
  assert.deepEqual(renderYamlPath([{ key: "dns" }], 2, { block: ["- 8.8.8.8"] }), ["  dns:", "    - 8.8.8.8"]);
  assert.deepEqual(renderYamlPath([{ key: "dns" }, { item: true }], 0, { inline: "1.1.1.1" }), ["dns:", "  - 1.1.1.1"]);
});

const NAMED = `options {
    directory "/var/cache/bind";
    recursion yes;
    allow-query { any; localhost; };
};
// zones
zone "epc.mnc001.mcc001.3gppnetwork.org" {
    type master; /* primary */
    file "/etc/bind/db.epc";
};
include "/etc/bind/named.conf.local";
`;

test("bind: outline of statements, blocks nested, address lists folded", () => {
  const out = confOutline(NAMED, "bind");
  assert.deepEqual(
    out.map((s) => [s.name, s.kind, s.detail]),
    [
      ["options", "block", ""],
      ["zone", "block", '"epc.mnc001.mcc001.3gppnetwork.org"'],
      ["include", "statement", '"/etc/bind/named.conf.local"'],
    ],
  );
  assert.deepEqual(out[0].children.map((c) => c.name), ["directory", "recursion", "allow-query"]);
  assert.deepEqual(out[0].children[2].children, []);
  assert.deepEqual(out[1].children.map((c) => c.name), ["type", "file"]);
  assert.equal(NAMED.slice(out[1].start, out[1].end).endsWith("};"), true);
});

test("bind: cursor context and breadcrumb", () => {
  const at = (needle: string) => NAMED.indexOf(needle) + needle.length;
  const c = cursorContext("bind", NAMED, at("    rec"));
  assert.equal(c.atStart, true);
  assert.equal(c.prefix, "rec");
  assert.deepEqual(c.blocks, ["options"]);
  const v = cursorContext("bind", NAMED, at("recursion y"));
  assert.equal(v.atStart, false);
  assert.equal(v.directive, "recursion");
  assert.equal(v.prefix, "y");
  assert.deepEqual(cursorContext("bind", NAMED, at("allow-query { an")).blocks, ["options", "allow-query"]);
  assert.equal(cursorContext("bind", NAMED, at("// zo")).inComment, true);
  assert.equal(cursorContext("bind", NAMED, at("/* pri")).inComment, true);
  assert.deepEqual(confPathAt("bind", NAMED, at("recursion y")).map((s) => s.label), ["options", "recursion"]);
  assert.deepEqual(confPathAt("bind", NAMED, at("file")).map((s) => s.label), ['zone "epc.mnc001.mcc001.3gppnetwork.org"', "file"]);
});

const FD = `# freeDiameter
Identity = "mme.localdomain";
Realm = "localdomain";
No_SCTP;
LoadExtension = "dict_s6a.fdx" : "conf";
ConnectPeer = "hss.localdomain" { ConnectTo = "127.0.0.8"; No_TLS; };
ConnectPeer = "smf.localdomain" {
    ConnectTo = "127.0.0.4";
    Port = 3868;
};
`;

test("freeDiameter: outline and context", () => {
  const out = confOutline(FD, "freediameter");
  assert.deepEqual(
    out.map((s) => [s.name, s.kind, s.detail]),
    [
      ["Identity", "statement", '"mme.localdomain"'],
      ["Realm", "statement", '"localdomain"'],
      ["No_SCTP", "flag", ""],
      ["LoadExtension", "statement", '"dict_s6a.fdx" : "conf"'],
      ["ConnectPeer", "block", '"hss.localdomain"'],
      ["ConnectPeer", "block", '"smf.localdomain"'],
    ],
  );
  assert.deepEqual(out[5].children.map((c) => c.name), ["ConnectTo", "Port"]);
  const at = (needle: string) => FD.indexOf(needle) + needle.length;
  const inPeer = cursorContext("freediameter", FD, at('    ConnectTo = "127.0'));
  assert.deepEqual(inPeer.blocks, ["ConnectPeer"]);
  assert.equal(inPeer.inString, true);
  assert.equal(inPeer.prefix, "127.0");
  assert.equal(inPeer.directive, "ConnectTo");
  const eq = cursorContext("freediameter", FD, at("Realm = "));
  assert.deepEqual(eq.words, ["Realm", "="]);
  assert.equal(eq.atStart, false);
  assert.equal(cursorContext("freediameter", FD, at("No_S")).atStart, true);
  assert.deepEqual(confPathAt("freediameter", FD, at("Port")).map((s) => s.label), ['ConnectPeer "smf.localdomain"', "Port"]);
});

const CHRONY = `# Welcome
pool 2.debian.pool.ntp.org iburst
! old style comment
server ntp.example.org iburst prefer # nearby
makestep 1 3
rtcsync
`;

test("chrony: directive lines, outline and context", () => {
  assert.deepEqual(chronyLines(CHRONY).map((d) => [d.name, d.args.join(" ")]), [
    ["pool", "2.debian.pool.ntp.org iburst"],
    ["server", "ntp.example.org iburst prefer"],
    ["makestep", "1 3"],
    ["rtcsync", ""],
  ]);
  assert.deepEqual(chronyOutline(CHRONY).map((d) => d.kind), ["statement", "statement", "statement", "flag"]);
  const at = (needle: string) => CHRONY.indexOf(needle) + needle.length;
  assert.deepEqual(cursorContext("chrony", CHRONY, at("make")), { atStart: true, prefix: "make", blocks: [], words: [], inComment: false, inString: false });
  const v = cursorContext("chrony", CHRONY, at("ntp.example.org ib"));
  assert.equal(v.directive, "server");
  assert.equal(v.prefix, "ib");
  assert.equal(cursorContext("chrony", CHRONY, at("# near")).inComment, true);
  assert.deepEqual(confPathAt("chrony", CHRONY, at("makestep 1")).map((s) => s.label), ["makestep 1"]);
});

test("offsets map to lines and columns", () => {
  const starts = lineStarts("ab\ncd\n\nef");
  assert.deepEqual(positionAt(starts, 0), { line: 0, col: 0 });
  assert.deepEqual(positionAt(starts, 4), { line: 1, col: 1 });
  assert.deepEqual(positionAt(starts, 6), { line: 2, col: 0 });
  assert.deepEqual(positionAt(starts, 8), { line: 3, col: 1 });
});
