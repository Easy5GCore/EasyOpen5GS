import { test } from "node:test";
import assert from "node:assert/strict";
import {
  argHint,
  byGroup,
  emptyLine,
  entriesOf,
  entryState,
  fieldErrors,
  firstWord,
  formLabel,
  manualDoc,
  normalized,
  pollSeconds,
  renderLine,
  setOpt,
  type ChronyConfig,
  type ChronySpec,
  type ConfEntry,
  type DirectiveDoc,
} from "./chrony.ts";

const server: DirectiveDoc = {
  name: "server", group: "Time sources", repeat: "add", sources: true, intro: "", description: "", docs: [{ name: "iburst", description: "Fast first sync." }],
  forms: [[{ name: "hostname", type: "host" }]],
  options: [{ name: "iburst" }, { name: "minpoll", value: { name: "poll", type: "int", min: -7, max: 24 } }],
} as unknown as DirectiveDoc;
const refclock: DirectiveDoc = {
  name: "refclock", group: "Time sources", repeat: "add", intro: "", description: "",
  docs: [{ name: "PPS", description: "Kernel PPS.", sub: [{ name: "clear", description: "Clear events." }] }],
  forms: [[{ name: "driver", type: "enum" }, { name: "parameter", type: "path" }]],
  drivers: [{ name: "PPS", param: { name: "device", type: "path", paths: ["/dev/pps*"] }, options: [{ name: "clear" }] }],
} as unknown as DirectiveDoc;
const allow: DirectiveDoc = {
  name: "allow", group: "NTP server", repeat: "order", intro: "", description: "", docs: [],
  forms: [[{ name: "all", type: "keyword", literal: "all", optional: true }, { name: "subnet", type: "subnet", optional: true }]],
} as unknown as DirectiveDoc;
const obsolete = { name: "dumponexit", group: "Miscellaneous", obsolete: "ignored", forms: [[]], docs: [] } as unknown as DirectiveDoc;

const entry = (x: Partial<ConfEntry>): ConfEntry => ({ file: "/etc/chrony/chrony.conf", line: 1, text: "", enabled: true, read: true, effective: true, ...x }) as ConfEntry;

test("directives are grouped; obsolete ones only when used", () => {
  const spec = { groups: ["Time sources", "NTP server", "Miscellaneous"], directives: [server, refclock, allow, obsolete] } as unknown as ChronySpec;
  const g = byGroup(spec);
  assert.deepEqual(g.get("Time sources")!.map((d) => d.name), ["server", "refclock"]);
  assert.deepEqual(g.get("Miscellaneous"), []);
  const cfg = { entries: [entry({ text: "dumponexit", parsed: { directive: "dumponexit", args: [] } })] } as unknown as ChronyConfig;
  assert.deepEqual(byGroup(spec, cfg).get("Miscellaneous")!.map((d) => d.name), ["dumponexit"]);
});

test("a directive's lines: in reading order first, then the others", () => {
  const cfg = {
    entries: [
      entry({ file: "/etc/chrony/chrony.conf", line: 9, text: "#server a", enabled: false, parsed: { directive: "server", args: ["a"] } }),
      entry({ file: "/etc/chrony/sources.d/x.sources", line: 2, text: "server b", order: 7, parsed: { directive: "server", args: ["b"] } }),
      entry({ file: "/etc/chrony/chrony.conf", line: 3, text: "server c", order: 2, parsed: { directive: "server", args: ["c"] } }),
      entry({ text: "server bad option", error: "bad", parsed: undefined, order: 3 }),
      entry({ text: "allow", parsed: { directive: "allow", args: ["", ""] } }),
    ],
  } as unknown as ChronyConfig;
  assert.deepEqual(entriesOf(cfg, server).map((e) => e.text), ["server c", "server bad option", "server b", "#server a"]);
  assert.equal(firstWord("! Server x"), "server");
});

test("lines render as chronyd reads them", () => {
  assert.equal(renderLine({ directive: "server", args: ["  time.example "], options: [{ name: "iburst" }, { name: "minpoll", value: "4" }] }), "server time.example iburst minpoll 4");
  assert.equal(renderLine({ directive: "allow", args: ["", "192.0.2.0/24"] }), "allow 192.0.2.0/24");
  assert.equal(renderLine({ directive: "allow", args: ["", ""] }), "allow");
  assert.equal(
    renderLine({ directive: "refclock", args: ["SHM", "0"], driver_options: [{ name: "perm", value: "0644" }], options: [{ name: "refid", value: "GPS" }] }),
    "refclock SHM 0:perm=0644 refid GPS",
  );
  assert.equal(renderLine({ directive: "log", args: [], options: [{ name: "tracking" }, { name: "statistics" }] }), "log tracking statistics");
});

test("new and parsed lines fill their form", () => {
  assert.deepEqual(emptyLine(server).args, [""]);
  assert.deepEqual(emptyLine(refclock).args, ["PPS", ""]);
  assert.deepEqual(normalized(allow, { directive: "allow", args: [] } as never).args, ["", ""]);
  assert.equal(formLabel(allow.forms![0]), "all? subnet?");
});

test("options toggle and keep their value", () => {
  let o = setOpt([], "iburst", true);
  o = setOpt(o, "minpoll", true, "4");
  o = setOpt(o, "minpoll", true, "6");
  assert.deepEqual(o, [{ name: "iburst", value: "" }, { name: "minpoll", value: "6" }]);
  assert.deepEqual(setOpt(o, "iburst", false), [{ name: "minpoll", value: "6" }]);
});

test("the manual explains options, drivers and driver options", () => {
  assert.equal(manualDoc(server.docs, "iburst")?.description, "Fast first sync.");
  assert.equal(manualDoc(refclock.docs, "pps")?.description, "Kernel PPS.");
  assert.equal(manualDoc(refclock.docs, "clear", "PPS")?.description, "Clear events.");
  assert.equal(manualDoc(refclock.docs, "nope"), undefined);
});

test("hints, states, errors and poll intervals", () => {
  assert.match(argHint({ name: "poll", type: "int", min: -7, max: 24 } as never), /whole number -7 to 24/);
  assert.match(argHint({ name: "f", type: "path", paths: ["/var/lib/chrony/**"] } as never), /allowed: \/var\/lib\/chrony/);
  assert.equal(entryState(entry({ overridden_by: { file: "/etc/chrony/conf.d/a.conf", line: 2 } })).label, "overridden");
  assert.equal(entryState(entry({ enabled: false })).label, "commented out");
  // As the API sends it: a commented-out line is not read either.
  assert.equal(entryState(entry({ enabled: false, read: false })).label, "commented out");
  assert.equal(entryState(entry({ read: false })).label, "not read");
  assert.equal(entryState(entry({ error: "x" })).label, "rejected");
  assert.equal(entryState(entry({})).label, "in use");
  assert.deepEqual(
    fieldErrors({ errors: [{ location: "body.changes[0].value.args.0", message: "not a host" }, { location: "body.changes[0].value.options.minpoll", message: "too big" }] }),
    { "args.0": "not a host", "options.minpoll": "too big" },
  );
  assert.deepEqual(fieldErrors({ detail: "conflict", errors: [] }), { "": "conflict" });
  assert.equal(pollSeconds(6), 64);
  assert.equal(pollSeconds(-2), 0.25);
});
