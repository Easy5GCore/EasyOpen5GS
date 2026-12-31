// Run: npm --prefix web test. The High availability page's logic: tabs, the
// takeover answer, the picture, the pairing wizards' checks, confirmations,
// history filters and the coverage of the field explanations.
import { test } from "node:test";
import assert from "node:assert/strict";
import type { HAStatusLike } from "./ha.ts";
import {
  REKEY_WARNING,
  rekeyRunning,
  rekeyScopeLabel,
  alignRows,
  EPDG_NODE_FIELDS,
  AGW_NODE_FIELDS,
  AGW_KEY_FIELDS,
  epdgNodeError,
  epdgNodesBody,
  epdgNodesErrors,
  epdgLive,
  EPDG_KEY_FIELDS,
  EPDG_KEY_COMMAND,
  epdgKeyError,
  epdgKeyState,
  epdgKeyValid,
  normEpdgKey,
  ALERT_HELP,
  IMS_SILENT_S,
  areaText,
  capFirst,
  nodeName,
  subnetOf,
  transitInfo,
  wrapWords,
  durationText,
  imsContact,
  imsModel,
  imsPairLines,
  imsWire,
  nodeRoles,
  LEAVE_PHRASE,
  leaveOutcome,
  unfinishedTakeOut,
  liveJoin,
  HA_FIELD_HELP,
  blockingCheck,
  countdown,
  eventTone,
  filterEvents,
  fieldHelp,
  fingerprintsMatch,
  settingsReview,
  forceReleasePhrase,
  formatCode,
  haTabs,
  holderTone,
  maintenanceReason,
  normCode,
  normFingerprint,
  offerStateText,
  pairFormErrors,
  peerAddressError,
  pairPicture,
  pairDiagramModel,
  pairNotices,
  replicationView,
  peerSilentNow,
  progressView,
  settingsFieldKeys,
  takeoverView,
  typedOK,
  validateHASearch,
  DISSOLVE_PHRASE,
  type PairForm,
} from "./hapage.ts";

const now = Date.parse("2026-01-02T03:04:05Z");
const ago = (s: number) => new Date(now - s * 1000).toISOString();

function status(over: Partial<HAStatusLike> = {}, peer: Partial<HAStatusLike["peer"]> = {}): HAStatusLike {
  return {
    node: "a",
    role: "active",
    term: 3,
    cost: 59997,
    data_term: 3,
    served_term: 3,
    maintenance: false,
    isolated: false,
    updated: ago(1),
    routing: {
      known: true,
      attached: true,
      upstream: "198.51.100.1",
      exclusive: true,
      peer_routed: true,
      peer_holds: false,
      own_cost: 59997,
      floating: ["203.0.113.10", "203.0.113.11"],
    },
    health: { ok: true },
    position: { mariadb: "bin.000003:120", mongo: ago(1) },
    eligible: false,
    watchdog: { feeding: true, softdog: "armed" },
    peer: {
      node: "b",
      role: "standby",
      term: 3,
      data_term: 3,
      management: "198.51.100.11",
      seen_link: ago(1),
      seen_mgmt: ago(1),
      bad_mac: false,
      lost: false,
      attached: true,
      eligible: true,
      caught_up: true,
      identity_ok: true,
      position: { mariadb: "bin.000003:120", mongo: ago(1) },
      health: { ok: true },
      ...peer,
    },
    last_transition: { from: "promoting", to: "active", at: ago(600), reason: "promoted" },
    ...over,
  };
}

test("a single node shows Overview, Pairing and History; a pair all five tabs", () => {
  assert.deepEqual(haTabs(false), ["overview", "pairing", "history"]);
  assert.deepEqual(haTabs(true), ["overview", "settings", "actions", "pairing", "history"]);
  assert.deepEqual(validateHASearch({ tab: "pairing" }), { tab: "pairing" });
  assert.deepEqual(validateHASearch({ tab: "nope" }), {});
});

test("takeover: a healthy pair can, and every reason it cannot is listed", () => {
  assert.equal(takeoverView(status(), now).ok, true);
  const t = takeoverView(status({}, { caught_up: false, attached: false }), now);
  assert.equal(t.ok, false);
  assert.ok(t.reasons.some((r) => r.includes("behind")));
  assert.ok(t.reasons.some((r) => r.includes("not attached")));
  const silent = takeoverView(status({}, { seen_link: ago(30), seen_mgmt: ago(40) }), now);
  assert.deepEqual(silent.reasons, ["the standby is not heard on either heartbeat path"]);
  const maint = takeoverView(status({ maintenance: true }), now);
  assert.ok(maint.reasons[0].startsWith("maintenance mode is on"));
  const standby = takeoverView(status({ role: "standby", eligible: false, not_eligible: "data term behind" }), now);
  assert.deepEqual(standby.reasons, ["data term behind"]);
  const fault = takeoverView(status({ role: "fault", eligible: false }), now);
  assert.ok(fault.reasons.includes("this node is in FAULT"));
  // Said once, when the eligibility already names the fault.
  const fault2 = takeoverView(status({ role: "fault", eligible: false, not_eligible: "the node is in FAULT" }), now);
  assert.deepEqual(fault2.reasons, ["the node is in FAULT"]);
});

test("the peer is silent when neither path was heard within 10 s", () => {
  assert.equal(peerSilentNow(status(), now), false);
  assert.equal(peerSilentNow(status({}, { seen_link: ago(95), seen_mgmt: ago(95) }), now), true);
  assert.equal(peerSilentNow(status({}, { seen_link: "0001-01-01T00:00:00Z", seen_mgmt: "0001-01-01T00:00:00Z" }), now), true);
  assert.equal(peerSilentNow(status({}, { seen_link: ago(95), seen_mgmt: ago(3) }), now), false);
});

test("the picture shows who announces the service addresses", () => {
  const p = pairPicture(status());
  assert.equal(p.holder, "self");
  assert.deepEqual(p.addresses, ["203.0.113.10", "203.0.113.11"]);
  assert.equal(p.peer.id, "b");
  const both = pairPicture(status({ routing: { ...status().routing, peer_holds: true, peer_cost: 59998 } }));
  assert.equal(both.holder, "both");
  assert.equal(holderTone(both.holder, false), "err");
  const none = pairPicture(status({ routing: { ...status().routing, own_cost: 0 } }));
  assert.equal(none.holder, "none");
  assert.equal(holderTone("none", true), "warn");
  const foreign = pairPicture(status({ routing: { ...status().routing, foreign: ["198.51.100.99"] } }));
  assert.equal(foreign.holder, "foreign");
  // A standby that reads no floating set falls back to its local addresses.
  const local = pairPicture(status({ routing: { ...status().routing, floating: undefined, local: ["203.0.113.10"] } }));
  assert.deepEqual(local.addresses, ["203.0.113.10"]);
});

test("join codes and fingerprints read as typed", () => {
  assert.equal(formatCode("ABCDEFGH12345678JKMN"), "ABCD-EFGH-1234-5678-JKMN");
  assert.equal(normCode("abcd-efgh-1234-5678-jkmn"), "ABCDEFGH12345678JKMN");
  assert.equal(normCode("ABCD EFGH IL0O 5678 JKMN"), "ABCDEFGH11005678JKMN");
  assert.equal(normCode("short"), "");
  assert.equal(normCode("ABCDEFGH12345678JKMU"), ""); // U is not Crockford
  const fp = "ab".repeat(32);
  assert.equal(normFingerprint(fp), Array(32).fill("AB").join(":"));
  assert.ok(fingerprintsMatch(fp, Array(32).fill("ab").join(":")));
  assert.ok(!fingerprintsMatch(fp, "cd".repeat(32)));
  assert.ok(!fingerprintsMatch("", ""));
  assert.equal(countdown(new Date(now + 65_000).toISOString(), now), "1:05");
  assert.equal(countdown(new Date(now - 1000).toISOString(), now), "expired");
});

const goodForm = (): PairForm => ({
  peer_address: "198.51.100.11",
  fingerprint: "AB".repeat(32),
  code: "ABCD-EFGH-1234-5678-JKMN",
  upstream_rid: "198.51.100.1",
  own: { management: "198.51.100.10", transit: "203.0.113.2", loopback: "203.0.113.30", link: "203.0.113.40" },
  peer: { management: "198.51.100.11", transit: "203.0.113.3", loopback: "203.0.113.31", link: "203.0.113.41" },
});

test("the joining node's address is an IPv4 address the node will probe", () => {
  assert.equal(peerAddressError(" 198.51.100.11 "), undefined);
  for (const [v, want] of [
    ["", /required/],
    ["198.51.100.11:8443", /port/],
    ["node-b.example.net", /IPv4/],
    ["https://198.51.100.11/", /IPv4/],
    ["0.0.0.0", /unspecified/],
    ["127.0.0.1", /loopback/],
    ["169.254.1.1", /link-local/],
    ["224.0.0.5", /multicast/],
    ["239.255.255.250", /multicast/],
    ["255.255.255.255", /broadcast/],
  ] as const) {
    assert.match(peerAddressError(v) ?? "", want, v);
  }
});

test("the Make a pair form checks every field before sending", () => {
  assert.deepEqual(pairFormErrors(goodForm(), "pair"), {});
  const f = goodForm();
  f.peer.link = f.own.link;
  f.own.transit = "not-an-ip";
  f.fingerprint = "AB:CD";
  f.code = "x";
  f.peer_address = "https://198.51.100.11/";
  const e = pairFormErrors(f, "pair");
  assert.match(e["peer.link"], /Also used for own.link/);
  assert.equal(e["own.transit"], "An IPv4 address.");
  assert.ok(e.fingerprint && e.code && e.peer_address);
  const g = goodForm();
  g.upstream_rid = g.own.loopback;
  assert.ok(pairFormErrors(g, "pair").upstream_rid);
  // Replace asks no addresses: the pair keeps its own.
  const r = goodForm();
  r.own.link = "";
  r.upstream_rid = "";
  assert.deepEqual(pairFormErrors(r, "replace"), {});
});

test("a failed check blocks the pairing, a warning does not", () => {
  assert.equal(blockingCheck([{ name: "a", ok: true }, { name: "b", ok: false, warning: true }]), null);
  assert.equal(blockingCheck([{ name: "a", ok: false }])?.name, "a");
  assert.equal(blockingCheck(undefined), null);
});

test("progress sums the steps up", () => {
  const v = progressView({
    kind: "join",
    state: "running",
    steps: [
      { name: "one", state: "done" },
      { name: "two", state: "running" },
      { name: "three", state: "pending" },
    ],
  });
  assert.equal(v.done, 1);
  assert.equal(v.total, 3);
  assert.equal(v.pct, 33);
  assert.equal(v.current?.name, "two");
  assert.equal(progressView(null).total, 0);
  assert.equal(offerStateText("burnt").tone, "err");
});

test("typed confirmations", () => {
  assert.equal(forceReleasePhrase("a"), "release node a");
  assert.ok(typedOK("  Release Node A ", forceReleasePhrase("a")));
  assert.ok(!typedOK("release node b", forceReleasePhrase("a")));
  assert.ok(typedOK("dissolve the pair", DISSOLVE_PHRASE));
});

test("history filters by kind and text", () => {
  const ev = [
    { at: ago(1), kind: "role", level: "warning", title: "standby → promoting", detail: "peer lost" },
    { at: ago(2), kind: "alert", level: "critical", title: "no standby", key: "pair-degraded" },
    { at: ago(3), kind: "alert_cleared", level: "info", title: "cleared: pair-degraded", key: "pair-degraded" },
    { at: ago(4), kind: "action", level: "info", title: "ha.maintenance", actor: "pat", data: { on: true, reason: "upgrade" } },
  ];
  assert.equal(filterEvents(ev, "all", "").length, 4);
  assert.equal(filterEvents(ev, "alert", "").length, 2);
  assert.equal(filterEvents(ev, "role", "").length, 1);
  assert.equal(filterEvents(ev, "all", "PAT").length, 1);
  assert.equal(filterEvents(ev, "all", "degraded").length, 2);
  assert.equal(eventTone(ev[1]), "err");
  assert.equal(eventTone(ev[2]), "ok");
  assert.equal(maintenanceReason(ev), "upgrade");
  assert.equal(maintenanceReason([{ ...ev[3], data: { on: false, reason: "done" } }]), "");
});

test("every field the page shows is explained", () => {
  // A settings body as GET /ha/settings returns it.
  const body = {
    paired: true,
    node: {
      hostname: "core-a",
      paired: true,
      interfaces: [],
      self: { id: "a", hostname: "core-a", management: "", transit: "", loopback: "", link: "", wireguard_public_key: "" },
      peer: { id: "b", hostname: "core-b", management: "", transit: "", loopback: "", link: "", wireguard_public_key: "" },
      upstream_rid: "198.51.100.1",
      transit_bfd: false,
    },
    peer_reported: { known: true, upstream_rid: "198.51.100.1", transit_bfd: false },
    routing_bfd: { interface: "eth1", ospf: true, enabled: true, rx_ms: 300, tx_ms: 300, multiplier: 3, effective: false },
    heartbeat_paths: [{ id: "link" }, { id: "management" }],
    pair_link: { interface: "ha0", port: 51844, local: "", peer: "", carries: "" },
    timers: [],
    files: [],
    alert_delivery: { channels: [], where: [] },
  };
  const missing = settingsFieldKeys(body).filter((k) => !fieldHelp(k));
  assert.deepEqual(missing, []);
  // The pairing form.
  const form = goodForm();
  const formKeys = ["peer_address", "fingerprint", "code", "upstream_rid", ...["own", "peer"].flatMap((s) => Object.keys(form.own).map((k) => `${s}.${k}`))];
  assert.deepEqual(
    formKeys.filter((k) => !fieldHelp(k)),
    [],
  );
  // No explanation is a stub.
  for (const [k, v] of Object.entries(HA_FIELD_HELP)) assert.ok(v.length >= 20, `${k} is not explained`);
  // Every controller alert key has its explanation.
  for (const k of [
    "archive-failed", "data-behind", "floating-outside-active", "implausible-cost", "override-routing", "peer-cost", "reseed-archived", "sysrq",
    "bad-peer", "clock", "dr-not-upstream", "foreign-holder", "identity", "isolated", "maintenance-long", "own-cost", "pair-degraded",
    "peer-silent-routed", "reboot-loop", "term-high", "waiting-routers", "watchdog", "heartbeat-path", "replication",
  ])
    assert.ok(ALERT_HELP[k], `alert ${k} is not explained`);
});

test("settingsReview works from the reviewed snapshot: applied stays applied after the settings refresh", () => {
  const step = { name: "Set transit_bfd", state: "done" };
  const done = { kind: "transit-bfd", state: "done", steps: [step] };
  const dry = { kind: "transit-bfd", state: "done", dry_run: true, steps: [step] };
  const reviewed = [{ key: "transit_bfd" }];
  // Opened: the dry run is still running.
  assert.deepEqual(settingsReview(reviewed, {}, {}, true), { planFailed: false, applied: false, canApply: false });
  // Planned: Apply is offered.
  assert.deepEqual(settingsReview(reviewed, { transit_bfd: dry }, {}, false), { planFailed: false, applied: false, canApply: true });
  // Applied: the refreshed settings have no change left, but the snapshot still says applied, and Apply is gone.
  assert.deepEqual(settingsReview(reviewed, { transit_bfd: dry }, { transit_bfd: done }, false), { planFailed: false, applied: true, canApply: false });
  // A refused dry run blocks Apply.
  const refused = { kind: "upstream", state: "failed", steps: [{ name: "Check the router", state: "failed" }] };
  assert.deepEqual(settingsReview([{ key: "upstream" }], { upstream: refused }, {}, false), { planFailed: true, applied: false, canApply: false });
  assert.equal(settingsReview([{ key: "upstream" }], { upstream: new Error("503") }, {}, false).canApply, false);
  // A failed apply is not applied.
  assert.equal(settingsReview(reviewed, { transit_bfd: dry }, { transit_bfd: { ...done, state: "failed" } }, false).applied, false);
  // Nothing reviewed: nothing to apply.
  assert.deepEqual(settingsReview([], {}, {}, false), { planFailed: false, applied: false, canApply: false });
});

test("leaveOutcome: checked, left, needs force, refused", () => {
  const steps = [{ name: "Check this node and the peer", state: "done", notes: [] }];
  assert.equal(leaveOutcome({ progress: { kind: "leave", state: "done", dry_run: true, steps }, needs_force: false }).kind, "ready");
  assert.equal(leaveOutcome({ progress: { kind: "leave", state: "done", steps }, needs_force: false }).kind, "done");
  const f = leaveOutcome({
    progress: { kind: "leave", state: "failed", steps, error: "step 1 (Check this node and the peer): leaving needs --force: node a answers on neither path" },
    needs_force: true,
  });
  assert.deepEqual(f, { kind: "force", text: "node a answers on neither path" });
  const r = leaveOutcome({ progress: { kind: "leave", state: "failed", steps, error: "step 1 (Check this node and the peer): this node is active" }, needs_force: false });
  assert.deepEqual(r, { kind: "refused", text: "this node is active" });
  assert.equal(typedOK(" Leave the Pair ", LEAVE_PHRASE), true);
});

test("unfinishedTakeOut: the newest dissolve or leave whose marker stayed", () => {
  assert.equal(unfinishedTakeOut([{ kind: "leave", unfinished: true }, { kind: "dissolve" }]), "leave");
  assert.equal(unfinishedTakeOut([{ kind: "data" }, { kind: "dissolve", unfinished: true }]), "dissolve");
  assert.equal(unfinishedTakeOut([{ kind: "data", unfinished: true }, { kind: "leave" }]), "");
  assert.equal(unfinishedTakeOut([]), "");
  assert.equal(unfinishedTakeOut(null), "");
});

test("liveJoin: a finished join (the node left since) does not block a new code", () => {
  assert.equal(liveJoin({ state: "done" }), "");
  assert.equal(liveJoin({ state: "idle" }), "");
  assert.equal(liveJoin(null), "");
  assert.equal(liveJoin({ state: "running" }), "running");
  assert.equal(liveJoin({ state: "failed" }), "failed");
});

test("pairDiagramModel puts node a left and the addresses on the announcing node", () => {
  const m = pairDiagramModel(status());
  assert.equal(m.nodes[0].id, "a");
  assert.equal(m.nodes[0].self, true);
  assert.equal(m.nodes[0].holds, true);
  assert.equal(m.nodes[1].holds, false);
  assert.deepEqual(m.nodes[1].addresses, []);
  assert.equal(m.holderTone, "ok");
  assert.equal(m.holderWords, "Advertised by Node A");
  // node b's own view: itself on the right
  const b = pairDiagramModel(status({ node: "b", role: "standby", routing: { ...status().routing, own_cost: 0, peer_holds: true, peer_cost: 59997 } }, { node: "a" }));
  assert.equal(b.nodes[0].id, "a");
  assert.equal(b.nodes[0].self, false);
  assert.equal(b.nodes[0].holds, true);
  assert.equal(b.nodes[1].self, true);
});

test("pairDiagramModel flags a double or missing announcement", () => {
  const both = pairDiagramModel(status({ routing: { ...status().routing, peer_holds: true, peer_cost: 59998 } }));
  assert.equal(both.holderTone, "err");
  assert.equal(both.nodes[0].holdsOk, false);
  const none = pairDiagramModel(status({ maintenance: true, routing: { ...status().routing, own_cost: 0, peer_holds: false } }));
  assert.equal(none.holderTone, "warn");
  assert.match(none.holderWords, /No Node/);
  const foreign = pairDiagramModel(status({ routing: { ...status().routing, foreign: ["203.0.113.9"] } }));
  assert.match(foreign.holderWords, /203\.0\.113\.9/);
});

test("pairDiagramModel carries each node's /32, ha0 and management addresses by node id", () => {
  const ids = [
    { id: "a", loopback: "192.0.2.10", link: "10.99.0.1", management: "198.51.100.1" },
    { id: "b", loopback: "192.0.2.11", link: "10.99.0.2", management: "198.51.100.2" },
  ];
  const m = pairDiagramModel(status(), ids);
  assert.equal(m.nodes[0].loopback, "192.0.2.10");
  assert.equal(m.nodes[0].link, "10.99.0.1");
  assert.equal(m.nodes[0].management, "198.51.100.1");
  assert.equal(m.nodes[1].link, "10.99.0.2");
  // without identities the addresses are empty, never invented
  assert.equal(pairDiagramModel(status()).nodes[0].loopback, "");
});

test("pairNotices calls out failover, a lost peer, maintenance, ineligibility and isolation", () => {
  assert.deepEqual(pairNotices(status()), []);
  const f = pairNotices(status({ action: { kind: "promote", started: "", deadline: "", reason: "peer silent" } }));
  assert.equal(f[0].tone, "warn");
  assert.match(f[0].text, /Failover in Progress: Promote \(peer silent\)/);
  const lost = pairNotices(status({}, { lost: true }));
  assert.equal(lost[0].tone, "err");
  assert.match(lost[0].text, /^Peer Lost: Node [AB] /);
  assert.match(pairNotices(status({ maintenance: true }))[0].text, /Maintenance/);
  const inel = pairNotices(status({ role: "standby", eligible: false, not_eligible: "mongo behind" }));
  assert.match(inel[0].text, /Cannot Take Over: Mongo behind/);
  assert.match(pairNotices(status({ isolated: true }))[0].text, /Isolated/);
  assert.equal(pairDiagramModel(status({ maintenance: true })).notices.length, 1);
});

test("replicationView is live while a heartbeat is fresh and unknown once the peer is silent", () => {
  const now = Date.parse("2026-01-01T00:10:00Z");
  const ago = (n: number) => new Date(now - n * 1000).toISOString();
  const live = replicationView(status({}, { seen_link: ago(1), seen_mgmt: ago(2), lost: false }), now);
  assert.equal(live.stale, false);
  assert.match(live.lines.join(" "), /In Step|Differ|None Yet/);
  // one path still heard: still live
  assert.equal(replicationView(status({}, { seen_link: ago(40), seen_mgmt: ago(2) }), now).stale, false);
  // both silent: unknown, with the last known state and its age
  const silent = replicationView(status({}, { seen_link: ago(40), seen_mgmt: ago(45) }), now);
  assert.equal(silent.stale, true);
  assert.match(silent.lines[1], /^Last Known: /);
  assert.equal(silent.lines[silent.lines.length - 1], "Last Heard: 40 s ago");
  // lost flag alone
  assert.equal(replicationView(status({}, { lost: true, seen_link: ago(1), seen_mgmt: ago(1) }), now).stale, true);
  assert.equal(replicationView(status({}, { lost: true, seen_link: "", seen_mgmt: "" }), now).lines.at(-1), "Last Heard: Never");
});

/* ------------------------------------------------------------ linked EasyIMS */

const NOW = Date.parse("2026-12-21T12:00:00Z");
const iso = (secAgo: number) => new Date(NOW - secAgo * 1000).toISOString();
const sess = (over = {}) => ({ state: "Established", up_seconds: 7440, sent: 3, received: 1, ...over });
const imsBody = (nodes: Parameters<typeof imsModel>[0] extends infer B ? (B extends { nodes: infer N } ? N : never) : never, over = {}) => ({
  paired: true,
  linked: true,
  link: { id: "lc_1", name: "ims.example.net", paired_at: iso(86400), last_contact_at: iso(20), last_contact_node: "a", bgp_address: "203.0.113.5", bgp_as: 65010 },
  nodes,
  ...over,
});
const ROLES = { a: "active", b: "standby" };

test("durationText", () => {
  assert.equal(durationText(5), "5 s");
  assert.equal(durationText(125), "2 min");
  assert.equal(durationText(7440), "2 h 4 min");
  assert.equal(durationText(7200), "2 h");
  assert.equal(durationText(90000), "1 d 1 h");
});

test("imsWire: established announcing, established standby, down, unknown", () => {
  const up = imsWire({ node: "a", reported: true, session: sess() });
  assert.deepEqual([up.tone, up.dashed, up.up, up.announcing], ["ok", false, true, true]);
  assert.equal(up.line1, "BGP Up: 2 h 4 min");
  assert.equal(up.line2, "Announcing: 3 Pools, Learning: 1 Prefix");
  const one = imsWire({ node: "a", reported: true, session: sess({ sent: 1, received: 0 }) });
  assert.equal(one.line2, "Announcing: 1 Pool");
  // The standby's session is healthy with nothing announced.
  const sb = imsWire({ node: "b", reported: true, session: sess({ sent: 0, received: 0 }) });
  assert.deepEqual([sb.tone, sb.dashed, sb.announcing], ["ok", false, false]);
  assert.equal(sb.line2, "Announcing: Nothing");
  const down = imsWire({ node: "b", reported: true, session: sess({ state: "Active", up_seconds: 0, sent: 0, received: 0 }) });
  assert.deepEqual([down.tone, down.dashed, down.up], ["err", true, false]);
  assert.equal(down.line1, "BGP Down (Active)");
  const unk = imsWire({ node: "b", reported: false, detail: "the node could not be asked: timeout" });
  assert.deepEqual([unk.tone, unk.dashed], ["neutral", true]);
  assert.match(unk.line2, /timeout/);
  const none = imsWire({ node: "b", reported: true, detail: "this node has no BGP neighbor for EasyIMS" });
  assert.equal(none.line1, "No BGP Neighbor");
  // The drawing's words: state in capitals, "Label: Value" lines.
  assert.equal(up.state, "UP");
  assert.deepEqual(up.lines, ["Uptime: 2 h 4 min", "Advertising: 3 UE Pools", "Learning: 1 Prefix"]);
  assert.deepEqual(sb.lines, ["Uptime: 2 h 4 min", "Advertising: Nothing"]);
  assert.equal(down.state, "DOWN");
  assert.equal(down.lines[0], "State: Active");
  assert.equal(unk.state, "UNKNOWN");
  assert.equal(none.state, "NO NEIGHBOR");
  assert.equal(none.lines.join(" "), "This node has no BGP neighbor for EasyIMS");
  for (const w of [up, sb, down, unk, none]) for (const l of w.lines) assert.doesNotMatch(l, / · /);
});

test("imsContact: fresh, silent past three minutes, never", () => {
  const l = { id: "x", name: "n", paired_at: iso(9999) };
  const fresh = imsContact({ ...l, last_contact_at: iso(12), last_contact_node: "b" }, NOW);
  assert.deepEqual([fresh.text, fresh.tone, fresh.silent], ["12 s Ago at Node B", "ok", false]);
  assert.equal(imsContact({ ...l, last_contact_at: iso(IMS_SILENT_S) }, NOW).silent, false);
  const old = imsContact({ ...l, last_contact_at: iso(IMS_SILENT_S + 1), last_contact_node: "a" }, NOW);
  assert.deepEqual([old.silent, old.tone], [true, "err"]);
  assert.equal(imsContact(l, NOW).text, "never since it was paired");
});

test("imsModel: healthy pair has no warnings", () => {
  const m = imsModel(imsBody([{ node: "a", reported: true, session: sess() }, { node: "b", reported: true, session: sess({ sent: 0, received: 0 }) }]), ROLES, NOW)!;
  assert.equal(m.linked, true);
  assert.equal(m.warnings.length, 0);
  assert.equal(m.bgp, "AS 65010 · 203.0.113.5");
  assert.equal(m.contact.text, "20 s Ago at Node A");
  assert.deepEqual(m.wires.map((w) => w.node), ["a", "b"]);
});

test("imsModel: a down standby session is red on the wire but not a warning; the active one is", () => {
  const down = { state: "Active", up_seconds: 0, sent: 0, received: 0 };
  const standbyDown = imsModel(imsBody([{ node: "a", reported: true, session: sess() }, { node: "b", reported: true, session: sess(down) }]), ROLES, NOW)!;
  assert.equal(standbyDown.wires[1].tone, "err");
  assert.equal(standbyDown.warnings.length, 0);
  const activeDown = imsModel(imsBody([{ node: "a", reported: true, session: sess(down) }, { node: "b", reported: true, session: sess({ sent: 0 }) }]), ROLES, NOW)!;
  assert.equal(activeDown.warnings.length, 1);
  assert.match(activeDown.warnings[0].text, /active Node A is down/);
  // After a switchover the warning follows the active node.
  const flipped = imsModel(imsBody([{ node: "a", reported: true, session: sess(down) }, { node: "b", reported: true, session: sess() }]), { a: "standby", b: "active" }, NOW)!;
  assert.equal(flipped.warnings.length, 0);
});

test("imsModel: the active node's session unreadable, or up but announcing nothing, warns", () => {
  const unreadable = imsModel(imsBody([{ node: "a", reported: false, detail: "bgpd is not running" }, { node: "b", reported: true, session: sess({ sent: 0 }) }]), ROLES, NOW)!;
  assert.match(unreadable.warnings[0].text, /cannot be read: bgpd is not running/);
  const quiet = imsModel(imsBody([{ node: "a", reported: true, session: sess({ sent: 0 }) }, { node: "b", reported: true, session: sess({ sent: 0 }) }]), ROLES, NOW)!;
  assert.match(quiet.warnings[0].text, /announces no UE pools/);
});

test("imsModel: EasyIMS silent warns, with the time", () => {
  const body = imsBody([{ node: "a", reported: true, session: sess() }, { node: "b", reported: true, session: sess({ sent: 0 }) }]);
  body.link.last_contact_at = iso(400);
  const m = imsModel(body, ROLES, NOW)!;
  assert.equal(m.warnings.length, 1);
  assert.match(m.warnings[0].text, /not been heard from for 6 min/);
  assert.equal(m.contact.tone, "err");
});

test("imsModel: not linked is the placeholder, no answer yet is null", () => {
  const withIfaces = imsModel({ paired: true, linked: false, nodes: [{ node: "a", reported: true, interfaces: { transit: "ens19", link: "ha0" } }, { node: "b", reported: false }] }, ROLES, NOW)!;
  assert.deepEqual(withIfaces.ifaces, { a: { transit: "ens19", link: "ha0" } });
  const m = imsModel({ paired: true, linked: false, nodes: [] }, ROLES, NOW)!;
  assert.deepEqual([m.linked, m.wires.length, m.warnings.length], [false, 0, 0]);
  assert.equal(imsModel(undefined, ROLES, NOW), null);
});

test("drawing words: node names, terms, OSPF areas, word wrap", () => {
  assert.equal(nodeName("b"), "Node B");
  assert.equal(capFirst("healthy"), "Healthy");
  assert.equal(areaText("0.0.0.0"), "0");
  assert.equal(areaText("0.0.0.51"), "51");
  assert.equal(areaText("0.0.1.0"), "256");
  assert.equal(areaText("10.1.0.0"), "10.1.0.0");
  assert.equal(areaText("7"), "7");
  assert.deepEqual(wrapWords("the node could not be asked: timeout", 20), ["the node could not", "be asked: timeout"]);
});

test("transitInfo: the upstream router's interface, else the only one with neighbors", () => {
  const r = {
    ospf: {
      neighbors: [
        { router_id: "192.0.2.1", interface: "ens19" },
        { router_id: "198.51.100.7", interface: "ens20" },
      ],
      interfaces: [
        { name: "dummy-amf", area: "0.0.0.0", passive: true, neighbors: 0 },
        { name: "ens19", area: "0.0.0.0", address: "192.0.2.22/24", passive: false, neighbors: 3 },
        { name: "ens20", area: "0.0.0.51", address: "198.51.100.9/28", passive: false, neighbors: 1 },
      ],
    },
  };
  assert.deepEqual(transitInfo(r, "192.0.2.1"), { area: "0", subnet: "192.0.2.0/24" });
  assert.deepEqual(transitInfo(r, "198.51.100.7"), { area: "51", subnet: "198.51.100.0/28" });
  // Upstream not a neighbor and two live interfaces: not known.
  assert.deepEqual(transitInfo(r, "203.0.113.9"), { area: "", subnet: "" });
  assert.deepEqual(transitInfo({ ospf: { neighbors: [], interfaces: [{ name: "ens19", area: "0.0.0.0", neighbors: 2 }] } }, "203.0.113.9"), { area: "0", subnet: "" });
  assert.deepEqual(transitInfo(undefined, "192.0.2.1"), { area: "", subnet: "" });
});

test("subnetOf: the network of an IPv4 interface address", () => {
  assert.equal(subnetOf("192.0.2.22/24"), "192.0.2.0/24");
  assert.equal(subnetOf("198.51.100.77/26"), "198.51.100.64/26");
  assert.equal(subnetOf("203.0.113.5/32"), "203.0.113.5/32");
  assert.equal(subnetOf("10.1.2.3/0"), "0.0.0.0/0");
  assert.equal(subnetOf("192.0.2.22"), "");
  assert.equal(subnetOf("2001:db8::1/64"), "");
  assert.equal(subnetOf(undefined), "");
});

test("imsModel: the drawing's EasyIMS card", () => {
  const body = imsBody([{ node: "a", reported: true, session: sess() }, { node: "b", reported: true, session: sess({ sent: 0, received: 0 }) }]);
  Object.assign(body.link, { version: "1.2.3", last_contact_from: "192.0.2.40" });
  const m = imsModel(body, ROLES, NOW)!;
  const row = (k: string) => m.card.rows.find((r) => r.k === k)?.v;
  assert.equal(row("BGP /32"), "203.0.113.5");
  assert.equal(row("BGP AS"), "65010");
  assert.equal(row("MGMT"), "192.0.2.40");
  assert.equal(row("Version"), "1.2.3");
  assert.equal(row("Last Contact"), "20 s ago (Node A)");
  assert.equal(row("UE Pools"), "3 From Node A");
  assert.deepEqual(m.card.status, { word: "Linked", tone: "ok" });
  assert.deepEqual(m.ifaces, {});
  // The UI URL wins over the calling address.
  Object.assign(body.link, { ui_url: "https://198.51.100.20:8443/" });
  assert.equal(imsModel(body, ROLES, NOW)!.card.rows.find((r) => r.k === "MGMT")?.v, "198.51.100.20");
  // Silent EasyIMS: the pill says so.
  body.link.last_contact_at = iso(400);
  assert.deepEqual(imsModel(body, ROLES, NOW)!.card.status, { word: "Silent", tone: "err" });
});

test("nodeRoles maps this node and its peer", () => {
  assert.deepEqual(nodeRoles(status({ node: "b", role: "standby" }, { node: "a", role: "active" })), { b: "standby", a: "active" });
});

test("imsModel: says where the BGP address came from, or that it is ambiguous", () => {
  const nodes = [{ node: "a", reported: true, session: sess() }, { node: "b", reported: true, session: sess({ sent: 0 }) }];
  const plan = imsBody(nodes);
  plan.link.bgp_source = "plan";
  assert.equal(imsModel(plan, ROLES, NOW)!.bgp, "AS 65010 · 203.0.113.5 (the core plan's only BGP neighbor)");
  const amb = imsBody(nodes);
  Object.assign(amb.link, { bgp_address: "", bgp_as: 0, bgp_candidates: ["203.0.113.5", "203.0.113.7"] });
  assert.equal(imsModel(amb, ROLES, NOW)!.bgp, "not known: could be 203.0.113.5, 203.0.113.7");
});

/* ------------------------------------------------------------ EasyIMS as a pair */

const PAIR = {
  node: "a",
  at: iso(20),
  nodes: [
    { id: "a", hostname: "ims-a", role: "active", management: "192.0.2.20", bgp_address: "198.51.100.36", version: "v1", holds: true },
    { id: "b", hostname: "ims-b", role: "standby", management: "192.0.2.21", bgp_address: "198.51.100.30", version: "v1", holds: false },
  ],
  health: { link_up: true, heartbeat_up: true, replication_ok: true, replication_lag_seconds: 0, replication_from: "a" },
  service: ["203.0.113.30", "203.0.113.31"],
};
const peers = (toA = {}, toB = {}) => [
  { ims: "a", address: "198.51.100.36", session: sess(toA) },
  { ims: "b", address: "198.51.100.30", session: sess(toB) },
];
const pairBody = (aPeers = peers(), bPeers = peers({ sent: 0 }, { sent: 0 }), pair: object = PAIR) => {
  const b = imsBody([
    { node: "a", reported: true, session: sess(), peers: aPeers },
    { node: "b", reported: true, session: sess({ sent: 0 }), peers: bPeers },
  ]);
  return { ...b, link: { ...b.link, pair } };
};

test("an EasyIMS pair: a card per EasyIMS node and a wire per core node and EasyIMS node", () => {
  const m = imsModel(pairBody(), ROLES, NOW)!;
  assert.ok(m.pair);
  assert.deepEqual(
    m.pair.cards.map((c) => [c.title, c.role, c.calling]),
    [
      ["EasyIMS A", "active", true],
      ["EasyIMS B", "standby", false],
    ],
  );
  const row = (c: number, k: string) => m.pair!.cards[c].rows.find((r) => r.k === k)!;
  assert.equal(row(0, "BGP /32").v, "198.51.100.36");
  assert.equal(row(1, "MGMT").v, "192.0.2.21");
  assert.equal(row(0, "Core Link").v, "Calling: 20 s Ago");
  assert.equal(row(1, "Core Link").v, "Not Calling");
  assert.equal(row(1, "Core Link").tone, undefined);
  assert.equal(row(0, "UE Pools").v, "3 From Node A");
  assert.equal(row(1, "UE Pools").v, "3 From Node A");
  assert.deepEqual(
    m.pair.wires.map((w) => w.title),
    ["BGP: Node A To IMS A (UP)", "BGP: Node A To IMS B (UP)", "BGP: Node B To IMS A (UP)", "BGP: Node B To IMS B (UP)"],
  );
  assert.deepEqual(m.pair.wires[0].lines, ["Advertising: 3 UE Pools"]);
  assert.deepEqual(m.pair.wires[3].lines, ["Advertising: Nothing"]);
  assert.deepEqual(
    m.pair.lines.map((l) => [l.title, l.tone, l.detail]),
    [
      ["Pair Link: WireGuard", "ok", ""],
      ["Management Heartbeat", "ok", ""],
      ["Replication: A -> B", "ok", "In Step"],
    ],
  );
  // The service /32s on the node that announces them, the note on the other.
  assert.deepEqual(m.pair.cards[0].service, ["203.0.113.30", "203.0.113.31"]);
  assert.deepEqual([m.pair.cards[1].service, m.pair.cards[1].serviceNote], [[], "None: Peer Advertises Them"]);
  const older = imsModel(pairBody(peers(), peers({ sent: 0 }, { sent: 0 }), { ...PAIR, service: undefined, nodes: PAIR.nodes.map(({ holds: _h, ...n }) => n) }), ROLES, NOW)!;
  assert.deepEqual(older.pair!.cards.map((c) => [c.service.length, c.serviceNote]), [[0, "Not Reported"], [0, "Not Reported"]]);
  const nobody = imsModel(pairBody(peers(), peers({ sent: 0 }, { sent: 0 }), { ...PAIR, nodes: PAIR.nodes.map((n) => ({ ...n, holds: false })) }), ROLES, NOW)!;
  assert.deepEqual(nobody.pair!.cards.map((c) => [c.serviceNote, c.serviceTone]), [["None Advertised", "warn"], ["None Advertised", "neutral"]]);
  assert.deepEqual(m.warnings, []);
  // A single EasyIMS keeps the single card.
  assert.equal(imsModel(imsBody([{ node: "a", reported: true, session: sess() }]), ROLES, NOW)!.pair, null);
});

test("an EasyIMS pair's warnings follow the active core node and the EasyIMS roles", () => {
  const down = { state: "Active", up_seconds: 0, sent: 0, received: 0 };
  const toStandbyDown = imsModel(pairBody(peers({}, down)), ROLES, NOW)!;
  assert.deepEqual(
    toStandbyDown.warnings.map((w) => w.tone),
    ["warn"],
  );
  assert.match(toStandbyDown.warnings[0].text, /Node A to IMS B \(standby\) is down: after an IMS takeover/);
  const toActiveDown = imsModel(pairBody(peers(down)), ROLES, NOW)!;
  assert.equal(toActiveDown.warnings[0].tone, "err");
  assert.match(toActiveDown.warnings[0].text, /IMS A \(active\) is down: the UE pools are not announced/);
  // The standby core node's sessions never warn.
  assert.deepEqual(imsModel(pairBody(peers(), peers(down, down)), ROLES, NOW)!.warnings, []);
  // No neighbor for an EasyIMS node on the active core node.
  const noNb = imsModel(pairBody([{ ims: "a", address: "198.51.100.36", session: sess() }]), ROLES, NOW)!;
  const w = noNb.pair!.wires[1];
  assert.equal(w.state, "NO NEIGHBOR");
  assert.equal(noNb.warnings[0].tone, "warn");
  // The standby EasyIMS calling the link instead: the active one is flagged.
  const swapped = imsModel(pairBody(peers(), peers({ sent: 0 }, { sent: 0 }), { ...PAIR, node: "b" }), ROLES, NOW)!;
  assert.equal(swapped.pair!.cards[0].rows.find((r) => r.k === "Core Link")!.tone, "warn");
  // A broken EasyIMS pair link is an error.
  const broken = imsModel(pairBody(peers(), peers({ sent: 0 }, { sent: 0 }), { ...PAIR, health: { link_up: false } }), ROLES, NOW)!;
  assert.equal(broken.pair!.lines[0].tone, "err");
  assert.ok(broken.warnings.some((x) => x.tone === "err" && x.text.includes("Pair Link: WireGuard (Down)")));
});

test("imsPairLines words the EasyIMS pair's three lines, the arrow top to bottom", () => {
  const none = imsPairLines(null);
  assert.deepEqual(none.map((l) => [l.key, l.tone, l.dashed, l.detail]), [
    ["link", "neutral", true, "Not Reported"],
    ["heartbeat", "neutral", true, "Not Reported"],
    ["replication", "neutral", true, "Not Reported"],
  ]);
  const up = imsPairLines({ link_up: true, heartbeat_up: false, replication_ok: true, replication_from: "b", replication_lag_seconds: 3 });
  assert.deepEqual(up.map((l) => [l.title, l.tone, l.detail]), [
    ["Pair Link: WireGuard", "ok", ""],
    ["Management Heartbeat", "err", "Down"],
    ["Replication: A <- B", "ok", "3 s Apart"],
  ]);
  assert.equal(up[2].from, "b");
  assert.deepEqual([imsPairLines({ replication_ok: false, replication_lag_seconds: 90, replication_from: "a" })[2].detail], ["1 min Behind"]);
  const lost = imsPairLines({ replication_ok: false })[2];
  assert.deepEqual([lost.title, lost.detail, lost.tone, lost.dashed], ["Replication: No Active Node", "Not Following", "err", true]);
});

test("alignRows: both panels get the same rows in the same order", () => {
  const self: [string, string, string?][] = [["Term", "2", "t"], ["Health", "ok"], ["Watchdog", "fed", "w"], ["Longest Stall", "0.1 s"]];
  const peer: [string, string, string?][] = [["Term", "1", "t"], ["Health", "ok"], ["Management", "10.0.0.2", "m"]];
  const [a, b] = alignRows(self, peer, "-");
  assert.deepEqual(a.map((r) => r[0]), ["Term", "Health", "Management", "Watchdog", "Longest Stall"]);
  assert.deepEqual(b.map((r) => r[0]), a.map((r) => r[0]));
  assert.deepEqual(a[2], ["Management", "-", "m"]);
  assert.deepEqual(b[3], ["Watchdog", "-", "w"]);
  assert.equal(b[0][1], "1");
});

test("ePDG switchover key: exactly 64 hex characters, pasted output tolerated", () => {
  const k = "ab".repeat(32);
  assert.ok(epdgKeyValid(k));
  assert.ok(epdgKeyValid(k.toUpperCase()));
  assert.ok(epdgKeyValid(`Switchover Key: ${k}\n`));
  assert.ok(!epdgKeyValid(k.slice(1)));
  assert.ok(!epdgKeyValid(k + "a"));
  assert.ok(!epdgKeyValid("zz".repeat(32)));
  assert.ok(!epdgKeyValid(""));
  assert.equal(normEpdgKey(` ${k.toUpperCase()} `), k);
  assert.equal(epdgKeyError(""), "");
  assert.equal(epdgKeyError(k), "");
  assert.match(epdgKeyError("abc"), /3 so far/);
  assert.match(epdgKeyError("xyz"), /Hex/);
  assert.equal(EPDG_KEY_COMMAND, "easycore-ha switchover-key");
});

test("ePDG switchover key state: not set, set, match, mismatch", () => {
  assert.deepEqual([epdgKeyState({ set: false }).text, epdgKeyState({ set: false }).tone], ["Not Set", "warn"]);
  assert.equal(epdgKeyState(undefined).text, "Not Set");
  const set = { set: true, key_id: "1ba3c0de11223344" };
  assert.equal(epdgKeyState(set).text, "Set (Key ID: 1ba3…)");
  assert.equal(epdgKeyState(set).match, "unknown");
  const ok = epdgKeyState(set, { available: true, reason: "" });
  assert.deepEqual([ok.match, ok.tone], ["match", "ok"]);
  const bad = epdgKeyState(set, { available: false, reason: "ePDG Switchover Key Does Not Match" });
  assert.deepEqual([bad.match, bad.tone, bad.matchText], ["mismatch", "err", "Does Not Match The ePDG"]);
  assert.equal(epdgKeyState(set, { available: false, reason: "Single Node: Nothing To Switch" }).match, "unknown");
  assert.equal(epdgKeyState({ set: false }, { available: false, reason: "ePDG Switchover Key Not Set" }).match, "unset");
});

test("ePDG switchover key: every field is explained and no state text can carry the key", () => {
  for (const k of EPDG_KEY_FIELDS) assert.ok(fieldHelp(k).length >= 20, `${k} is not explained`);
  const key = "cd".repeat(32);
  const st = epdgKeyState({ set: true, key_id: "1ba3c0de11223344" }, { available: true, reason: "" });
  assert.ok(!JSON.stringify(st).includes(key));
  assert.ok(!JSON.stringify(st).includes("1ba3c0de11223344"), "only the short ID prefix is shown");
});

test("ePDG nodes: address or address:port, port range, no duplicates, at most two", () => {
  for (const ok of ["198.51.100.60", "198.51.100.60:7846", "2001:db8::60", "[2001:db8::60]:8000", " 203.0.113.5 "]) assert.equal(epdgNodeError(ok), "", ok);
  for (const bad of ["198.51.100", "256.1.1.1", "host.example", "198.51.100.60:0", "198.51.100.60:65536", "198.51.100.60:x", "[198.51.100.1]:80", "2001:db8::zz"]) assert.notEqual(epdgNodeError(bad), "", bad);
  assert.deepEqual(epdgNodesErrors(["198.51.100.60", "198.51.100.61"]), ["", ""]);
  assert.deepEqual(epdgNodesErrors(["198.51.100.60", "198.51.100.60:7846"]), ["", "Listed twice."]);
  assert.deepEqual(epdgNodesErrors(["198.51.100.60", ""]), ["", ""]);
  assert.deepEqual(epdgNodesBody([" 198.51.100.60 ", "", "198.51.100.61", "203.0.113.1"]), ["198.51.100.60", "198.51.100.61"]);
  assert.deepEqual(epdgNodesBody(["", ""]), []);
});

test("Wi-Fi gateway nodes and switchover key: the same cards, their own fields explained, the key state names the gateway", () => {
  for (const k of [...AGW_NODE_FIELDS, ...AGW_KEY_FIELDS]) assert.ok(fieldHelp(k).length >= 20, `${k} is not explained`);
  const set = { set: true, key_id: "1ba3c0de11223344" };
  assert.equal(epdgKeyState(set, { available: false, reason: "Wi-Fi Gateway Switchover Key Does Not Match" }, "Wi-Fi Gateway").matchText, "Does Not Match The Wi-Fi Gateway");
  assert.equal(epdgKeyState(set, { available: false, reason: "Wi-Fi Gateway Switchover Key Not Set" }, "Wi-Fi Gateway").matchText, "The Wi-Fi Gateway Pair Has No Key Yet");
  assert.equal(epdgKeyState(set, { available: true, reason: "" }, "Wi-Fi Gateway").matchText, "Matches The Wi-Fi Gateway");
});

test("ePDG nodes: live role from the cluster model; fields explained", () => {
  const nodes = [{ management: "198.51.100.60", role: "active", answering: true }, { management: "198.51.100.61", role: "", answering: false }];
  assert.deepEqual(epdgLive("198.51.100.60:7846", nodes), { text: "Answering: active", tone: "ok" });
  assert.deepEqual(epdgLive("198.51.100.61", nodes), { text: "Not Answering", tone: "err" });
  assert.equal(epdgLive("198.51.100.62", nodes).text, "Not Known");
  assert.equal(epdgLive("198.51.100.62", undefined).text, "Not Known");
  for (const k of EPDG_NODE_FIELDS) assert.ok(fieldHelp(k).length >= 20, k);
});

test("rotate pair link keys: every field is explained, the scopes read, the warning says what happens", () => {
  for (const k of ["rekey.scope", "rekey.downtime", "rekey.rollback", "rekey.proof", "rekey.not_covered"]) assert.ok(fieldHelp(k).length >= 20, `${k} is not explained`);
  assert.equal(rekeyScopeLabel("both", "a", "b"), "Both nodes (A and B)");
  assert.equal(rekeyScopeLabel("this", "a", "b"), "Node A only");
  assert.equal(rekeyScopeLabel("peer", "a", "b"), "Node B only");
  assert.equal(rekeyScopeLabel("peer", "", ""), "Node ? only");
  assert.match(REKEY_WARNING, /ha0 drops for a few seconds; the management heartbeat keeps the pair up/);
  assert.equal(rekeyRunning({ kind: "rekey", state: "running" }), true);
  assert.equal(rekeyRunning({ kind: "rekey", state: "done" }), false);
  assert.equal(rekeyRunning({ kind: "dissolve", state: "running" }), false);
  assert.equal(rekeyRunning(undefined), false);
});
