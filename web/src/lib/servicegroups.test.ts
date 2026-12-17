// Run: npm --prefix web test. The Services page's role groups.
import { test } from "node:test";
import assert from "node:assert/strict";
import { groupServices, serviceGroup, unitTitle } from "./servicegroups.ts";

test("units fall into role groups", () => {
  assert.equal(serviceGroup("open5gs-mmed.service", "epc"), "access");
  assert.equal(serviceGroup("open5gs-amfd.service", "5gc"), "access");
  assert.equal(serviceGroup("open5gs-sgwud.service", "epc"), "sessions");
  assert.equal(serviceGroup("open5gs-pcrfd.service", "epc"), "subscriber");
  assert.equal(serviceGroup("open5gs-scpd.service", "5gc"), "framework");
  assert.equal(serviceGroup("mongod.service", "data"), "data");
  assert.equal(serviceGroup("named.service", "host"), "platform");
  assert.equal(serviceGroup("prometheus-node-exporter.service", "host"), "platform");
  assert.equal(serviceGroup("easyopen5gs-api.service", "management"), "management");
  assert.equal(serviceGroup("easyopen5gs-net-guard.service", ""), "management");
  assert.equal(serviceGroup("something.service", ""), "other");
});

test("groups come in page order, functions in sidebar order", () => {
  const g = groupServices([
    { name: "named.service", group: "host" },
    { name: "open5gs-amfd.service", group: "5gc" },
    { name: "open5gs-mmed.service", group: "epc" },
    { name: "open5gs-upfd.service", group: "5gc" },
    { name: "open5gs-smfd.service", group: "5gc" },
  ]);
  assert.deepEqual(
    g.map((x) => [x.group.key, x.units.map((u) => u.name)]),
    [
      ["access", ["open5gs-mmed.service", "open5gs-amfd.service"]],
      ["sessions", ["open5gs-smfd.service", "open5gs-upfd.service"]],
      ["platform", ["named.service"]],
    ],
  );
});

test("units that share a component's title get their own", () => {
  assert.equal(unitTitle({ name: "prometheus.service", title: "Prometheus" }), "Prometheus");
  assert.equal(unitTitle({ name: "prometheus-node-exporter.service", title: "Prometheus" }), "Node exporter");
  assert.equal(unitTitle({ name: "prometheus-bind-exporter.service", title: "Prometheus" }), "BIND exporter");
  assert.equal(unitTitle({ name: "prometheus-frr-exporter.service", title: "FRR" }), "FRR exporter");
  assert.equal(unitTitle({ name: "frr.service", title: "FRR" }), "FRR (routing)");
  assert.equal(unitTitle({ name: "named.service", title: "DNS (BIND)" }), "DNS (BIND)");
  assert.equal(unitTitle({ name: "something.service" }), "something");
  assert.equal(serviceGroup("frr.service", "host"), "platform");
  assert.equal(serviceGroup("prometheus-frr-exporter.service", "host"), "platform");
});
