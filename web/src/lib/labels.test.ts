// Run: npm --prefix web test. Human words for raw identifiers.
import { test } from "node:test";
import assert from "node:assert/strict";
import { actorLabel, listener, listenerText, pei, peiText, roleLabel, routeOrigin } from "./labels.ts";

test("the EasyIMS link's principal reads as the link", () => {
  assert.equal(actorLabel("link:ims.example.net"), "EasyIMS link (ims.example.net)");
  assert.equal(actorLabel("admin"), "admin");
  assert.equal(actorLabel(""), "");
  assert.equal(actorLabel(undefined), "");
});

test("equipment identifiers lose their type prefix", () => {
  assert.deepEqual(pei("imeisv-4370816125816151"), { kind: "IMEISV", value: "4370816125816151" });
  assert.deepEqual(pei("imei-490154203237518"), { kind: "IMEI", value: "490154203237518" });
  assert.equal(peiText("imeisv-4370816125816151"), "IMEISV 4370816125816151");
  assert.equal(peiText("4370816125816151"), "4370816125816151");
  assert.equal(peiText(""), "");
});

test("route origins are words", () => {
  assert.equal(routeOrigin("ospf").label, "OSPF");
  assert.equal(routeOrigin("bgp").label, "BGP");
  assert.equal(routeOrigin("kernel").label, "Connected");
  assert.equal(routeOrigin("connected").label, "Connected");
  assert.equal(routeOrigin("static").label, "Static");
  assert.equal(routeOrigin("ra").label, "Router advertisement");
  assert.match(routeOrigin("kernel").tip, /"kernel"/);
  assert.equal(routeOrigin("kernel", "frr").label, "Kernel");
  assert.equal(routeOrigin("connected", "frr").label, "Connected");
  assert.equal(routeOrigin("ospf", "frr").label, "OSPF");
  assert.equal(routeOrigin("mrt").label, "Mrt");
  assert.equal(routeOrigin("").label, "—");
});

test("listener roles are protocol names", () => {
  assert.equal(roleLabel("sbi"), "SBI (HTTP/2)");
  assert.equal(roleLabel("gtpc"), "GTP-C");
  assert.equal(roleLabel("pfcp"), "PFCP");
  assert.equal(roleLabel("diameter-tls"), "Diameter over TLS");
  assert.equal(roleLabel("S1-U (GTPU)"), "S1-U (GTP-U)");
  assert.equal(roleLabel("N2 (NGAP)"), "N2 (NGAP)");
});

test("used-by strings parse into owner, role and EasyIMS", () => {
  assert.deepEqual(listener("Open5GS AMF sbi"), { owner: "AMF", role: "SBI (HTTP/2)", easyims: false });
  assert.deepEqual(listener("Open5GS PCF sbi (EasyIMS)"), { owner: "PCF", role: "SBI (HTTP/2)", easyims: true });
  assert.deepEqual(listener("BIND DNS (EasyIMS)"), { owner: "BIND DNS", role: "", easyims: true });
  assert.equal(listenerText("Open5GS SMF gtpc"), "Open5GS SMF GTP-C");
  assert.equal(listenerText("Open5GS AMF metrics (EasyIMS)"), "Open5GS AMF metrics, open to EasyIMS");
  assert.equal(listenerText("Open5GS UPF N3 (GTPU)"), "Open5GS UPF N3 (GTP-U)");
  assert.equal(listenerText("Dynamic routing (BGP)"), "Dynamic routing (BGP)");
  // The NTP service address's rule (UDP 123): its own owner, not EasyIMS's.
  assert.deepEqual(listener("Chrony NTP (RAN time)"), { owner: "Chrony NTP (RAN time)", role: "", easyims: false });
  assert.deepEqual(listener("Chrony NTS-KE (RAN time)"), { owner: "Chrony NTS-KE (RAN time)", role: "", easyims: false });
  assert.equal(listenerText(""), "");
});
