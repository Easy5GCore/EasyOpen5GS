// Run: npm --prefix web test. The settings catalog in the Advanced editor:
// directive scopes, snippets, hover text, search and the light checks.
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  bindSnippet,
  chronySnippet,
  directiveOf,
  fdSnippet,
  findDirective,
  hoverMarkdown,
  lintConf,
  searchEntries,
  statementEntries,
  valueChoices,
  yamlValue,
  type Entry,
} from "./editorcatalog.ts";

const bind = (key: string, type: string, syntax: string, extra: Partial<Entry> = {}): Entry => ({
  key,
  kind: "bind",
  name: key.split(/[:.]/).pop()!,
  type,
  // As the catalog writes it: what it does, then the grammar.
  description: `What it does.\n\nSyntax: ${syntax}`,
  ...extra,
});

const BIND: Entry[] = [
  bind("bind:options", "string", "options { ... };"),
  bind("bind:zone", "string", "zone <string> [ <class> ] { type primary; file <quoted_string>; ... };"),
  bind("bind:acl", "string", "acl <string> { <address_match_element>; ... };"),
  bind("bind:include", "string", "include <quoted_string>;"),
  bind("bind:options.recursion", "enum", "recursion <boolean>;", { values: ["yes", "no"], default: "yes" }),
  bind("bind:options.check-names", "enum", "check-names ( primary | master | secondary | slave | response ) ( fail | warn | ignore );", {
    values: ["primary", "response ) ( fail", "warn"],
  }),
  bind("bind:options.listen-on", "string", "listen-on [ port <integer> ] [ tls <string> ] { <address_match_element>; ... };"),
  bind("bind:options.forward", "enum", "forward ( first | only );", { values: ["first", "only"] }),
  bind("bind:options.max-cache-size", "string", "max-cache-size ( default | unlimited | <sizeval> | <percentage> );"),
  bind("bind:options.forwarders", "string", "forwarders [ port <integer> ] { ( <ipv4_address> | <ipv6_address> ) [ port <integer> ]; ... };"),
  bind("bind:zone.file", "string", "file <quoted_string>;"),
  bind("bind:zone.notify-delay", "int", "notify-delay <integer>;", { default: "5" }),
  bind("bind:zone.forward", "enum", "forward ( first | only );", { values: ["first", "only"] }),
];

const FD: Entry[] = [
  { key: "fd:Identity", kind: "fd", name: "Identity", type: "string", default_text: "hostname's FQDN", example: 'Identity = "aaa.koganei.freediameter.net";', url: "https://example.org/fd" },
  { key: "fd:Port", kind: "fd", name: "Port", type: "int", default: "3868", example: "Port = 3868;" },
  { key: "fd:No_SCTP", kind: "fd", name: "No_SCTP", type: "flag", example: "No_SCTP;" },
  { key: "fd:RouteRecordInAnswers", kind: "fd", name: "RouteRecordInAnswers", type: "enum", values: ["Always", "Never"], default: "Always" },
  { key: "fd:LoadExtension", kind: "fd", name: "LoadExtension", type: "string", example: 'LoadExtension = "/path/to/extension" [ : "/optional/configuration/file" ] ;' },
  { key: "fd:TLS_Cred", kind: "fd", name: "TLS_Cred", type: "string", example: 'TLS_Cred = "<x509 certif file.PEM>" , "<x509 private key file.PEM>";' },
  { key: "fd:ConnectPeer", kind: "fd", name: "ConnectPeer", type: "string", multi: true },
];

const CHRONY: Entry[] = [
  { key: "chrony:server", kind: "chrony", name: "server", type: "string", example: "presend 9" },
  { key: "chrony:makestep", kind: "chrony", name: "makestep", type: "string", example: "makestep 0.1 3" },
  { key: "chrony:driftfile", kind: "chrony", name: "driftfile", type: "string", example: "driftfile @CHRONYVARDIR@/drift" },
  { key: "chrony:rtcsync", kind: "chrony", name: "rtcsync", type: "flag" },
  { key: "chrony:allow", kind: "chrony", name: "allow", type: "string", description: "Syntax: allow [all] [subnet]\n\nAllows NTP clients." },
];

test("directives: name and scope from the catalog key", () => {
  assert.deepEqual(directiveOf(BIND[4]), { name: "recursion", block: "options" });
  assert.deepEqual(directiveOf(BIND[0]), { name: "options", block: null });
  assert.deepEqual(directiveOf(FD[0]), { name: "Identity", block: null });
  const y = directiveOf({ key: "yaml:amf.ngap.server[].address", kind: "yaml", name: "address", type: "string" });
  assert.equal(y.name, "address");
  assert.equal(y.path?.length, 5);
});

test("BIND statements fit their block", () => {
  const names = (blocks: string[]) => statementEntries("bind", BIND, blocks).map((e) => directiveOf(e).name);
  assert.deepEqual(names([]), ["options", "zone", "acl", "include"]);
  assert.deepEqual(names(["options"]), ["recursion", "check-names", "listen-on", "forward", "max-cache-size", "forwarders"]);
  assert.deepEqual(names(["zone"]), ["file", "notify-delay", "forward"]);
  assert.deepEqual(names(["options", "allow-query"]), []);
  assert.ok(names(["view"]).includes("zone"));
  assert.equal(findDirective("bind", BIND, ["zone"], "forward")?.key, "bind:zone.forward");
  assert.equal(findDirective("freediameter", FD, [], "identity")?.key, "fd:Identity");
  assert.deepEqual(statementEntries("freediameter", FD, ["ConnectPeer"]), []);
});

test("BIND snippets follow the Syntax line", () => {
  const s = (key: string) => bindSnippet(BIND.find((e) => e.key === key)!);
  assert.equal(s("bind:options"), "options {\n\t$0\n};");
  assert.equal(s("bind:zone"), 'zone "${1:example.org}" {\n\ttype primary;\n\tfile "$2";\n};');
  assert.equal(s("bind:acl"), "acl ${1:name} { ${2:any}; };");
  assert.equal(s("bind:include"), 'include "$1";');
  assert.equal(s("bind:options.recursion"), "recursion ${1|yes,no|};");
  assert.equal(s("bind:options.check-names"), "check-names ${1|primary,master,secondary,slave,response|} ${2|fail,warn,ignore|};");
  assert.equal(s("bind:options.listen-on"), "listen-on { ${1:any}; };");
  assert.equal(s("bind:options.max-cache-size"), "max-cache-size ${1|default,unlimited|};");
  assert.equal(s("bind:options.forwarders"), "forwarders { ${1:127.0.0.1}; };");
  assert.equal(s("bind:zone.notify-delay"), "notify-delay ${1:5};");
  assert.deepEqual(valueChoices(BIND[5]), ["primary", "warn"]);
});

test("freeDiameter snippets: Key = value;, flags, enums, quoted values", () => {
  const s = (name: string) => fdSnippet(FD.find((e) => e.name === name)!);
  assert.equal(s("Identity"), 'Identity = "${1:aaa.koganei.freediameter.net}";');
  assert.equal(s("Port"), "Port = ${1:3868};");
  assert.equal(s("No_SCTP"), "No_SCTP;");
  assert.equal(s("RouteRecordInAnswers"), "RouteRecordInAnswers = ${1|Always,Never|};");
  assert.equal(s("LoadExtension"), 'LoadExtension = "${1:/path/to/extension}";');
  assert.equal(s("TLS_Cred"), 'TLS_Cred = "${1:x509 certif file.PEM}" , "${2:x509 private key file.PEM}";');
  assert.match(s("ConnectPeer"), /^ConnectPeer = "\$\{1:[^}]+\}" \{ ConnectTo = "\$\{2:127\.0\.0\.1\}"; No_TLS; \};$/);
});

test("chrony snippets: directive and arguments", () => {
  const s = (name: string) => chronySnippet(CHRONY.find((e) => e.name === name)!);
  assert.equal(s("server"), "server ${1:ntp.example.org} iburst");
  assert.equal(s("makestep"), "makestep ${1:0.1 3}");
  assert.equal(s("driftfile"), "driftfile ${1:/var/lib/chrony/drift}");
  assert.equal(s("rtcsync"), "rtcsync");
  assert.equal(s("allow"), "allow $1");
});

test("YAML values: defaults, choices, lists and example blocks", () => {
  const e = (x: Partial<Entry>): Entry => ({ key: "yaml:a.b", kind: "yaml", name: "b", type: "string", ...x });
  assert.deepEqual(yamlValue(e({ type: "int", default: "38412" })), { inline: "${1:38412}" });
  assert.deepEqual(yamlValue(e({ type: "bool", default: "true" })), { inline: "${1|true,false|}" });
  assert.deepEqual(yamlValue(e({ type: "enum", values: ["debug", "info"], default: "info" })), { inline: "${1|info,debug|}" });
  assert.deepEqual(yamlValue(e({ example: "70" })), { inline: '"${1:70}"' });
  assert.deepEqual(yamlValue(e({ type: "list", example: "10.0.0.5" })), { inline: "${1:10.0.0.5}" });
  assert.deepEqual(yamlValue(e({ type: "list", example: "- a\n- b" })), { block: ["- ${1:a}"] });
  assert.deepEqual(yamlValue(e({ type: "section", example: "value: 3240" })), { block: ["value: 3240$0"] });
  assert.deepEqual(yamlValue(e({ type: "section" })), { block: ["$0"] });
});

test("hover text: name, type, default, syntax, values, link", () => {
  const md = hoverMarkdown(BIND[4], "BIND");
  assert.match(md, /^\*\*recursion\*\* · `enum` · default: `yes`/);
  assert.match(md, /```\nrecursion <boolean>;\n```/);
  assert.match(md, /What it does\./);
  assert.match(md, /Values: `yes` · `no`/);
  const fd = hoverMarkdown(FD[0], "freeDiameter");
  assert.match(fd, /default: hostname's FQDN/);
  assert.match(fd, /\[freeDiameter documentation ↗\]\(https:\/\/example\.org\/fd\)/);
  assert.match(hoverMarkdown({ key: "fd:x", kind: "fd", name: "x", type: "string", description: "a_b *c*" }), /a\\_b \\\*c\\\*/);
});

test("Insert option search ranks names over descriptions", () => {
  const hits = searchEntries(BIND, "forward");
  assert.deepEqual(hits.slice(0, 2).map((e) => e.key).sort(), ["bind:options.forward", "bind:zone.forward"]);
  assert.equal(hits[2].key, "bind:options.forwarders");
  assert.deepEqual(searchEntries(BIND, "forward zone").map((e) => e.key), ["bind:zone.forward"]);
  assert.equal(searchEntries(BIND, "what it does").length, BIND.length);
  assert.equal(searchEntries(BIND, "forward", (e) => e.key.startsWith("bind:zone"))[0].key, "bind:zone.forward");
});

test("checks: unknown directives, a missing ;, values off the list", () => {
  const fd = 'Identity = "mme";\nIdentiy = "x";\nPort = 3868\nRealm = "r";\nRouteRecordInAnswers = Sometimes;\n';
  assert.deepEqual(
    lintConf("freediameter", fd, FD).map((p) => [fd.slice(p.start, p.end), p.severity]),
    [
      ["Identiy", "warning"],
      ["Realm", "error"],
      ["Sometimes", "warning"],
    ],
  );
  const chrony = "server a iburst\nmakestp 1 3\n# x\n";
  assert.deepEqual(lintConf("chrony", chrony, CHRONY).map((p) => chrony.slice(p.start, p.end)), ["makestp"]);
  const named = "options {\n  recursion maybe;\n  forward only;\n};\nzone \"x\" { forward sometimes; };\n";
  assert.deepEqual(lintConf("bind", named, BIND).map((p) => named.slice(p.start, p.end)), ["maybe", "sometimes"]);
  assert.deepEqual(lintConf("chrony", chrony, []), []);
});
