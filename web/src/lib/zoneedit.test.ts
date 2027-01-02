import { test } from "node:test";
import assert from "node:assert/strict";
import { parseZoneText, recordLine, recordProblems, recordTypes, sameRecords, toZoneText, typeOrder, valueOf, withValue, type OpRecord } from "./zoneedit.ts";

test("every record type has its words and an example", () => {
  assert.deepEqual(Object.keys(recordTypes), typeOrder);
  for (const t of typeOrder) {
    assert.ok(recordTypes[t].explain.length > 10, t);
    assert.ok(recordTypes[t].example, t);
  }
});

test("the Advanced view round-trips the records", () => {
  const rs: OpRecord[] = [
    { name: "wo.example.net", address: "192.0.2.60" },
    { name: "nrf.5gc.mnc001.mcc001.3gppnetwork.org", address: "192.0.2.99", override: true },
    { name: "_sip._udp.voice.example.net", type: "SRV", address: "", data: "0 0 5060 sip.voice.example.net.", ttl: 120 },
    { name: "voice.example.net", type: "NAPTR", address: "", data: '10 50 "s" "SIP+D2U" "" _sip._udp.voice.example.net.' },
    { name: "voice.example.net", type: "TXT", address: "", data: '"carrier; voice"' },
    { name: "v6.example.net", type: "AAAA", address: "2001:db8::5" },
  ];
  const { records, errors } = parseZoneText(toZoneText(rs));
  assert.deepEqual(errors, []);
  assert.ok(sameRecords(records, rs), JSON.stringify(records));
  assert.equal(recordLine(rs[1]), "nrf.5gc.mnc001.mcc001.3gppnetwork.org. IN A 192.0.2.99 ; override");
  assert.equal(recordLine(rs[2]), "_sip._udp.voice.example.net. 120 IN SRV 0 0 5060 sip.voice.example.net.");
});

test("bad lines name their line", () => {
  const { records, errors } = parseZoneText("a.example.net IN BOGUS x\n\nb.example.net IN SRV 0 0 1 t. ; override\nc.example.net A\n");
  assert.equal(records.length, 0);
  assert.deepEqual(
    errors.map((e) => e.line),
    [1, 3, 4],
  );
});

test("values go to address or data by type", () => {
  assert.deepEqual(withValue({ name: "a.example.net" }, " 192.0.2.1 "), { name: "a.example.net", address: "192.0.2.1" });
  assert.deepEqual(withValue({ name: "c.example.net", type: "CNAME" }, "x.example.net."), {
    name: "c.example.net",
    type: "CNAME",
    address: "",
    data: "x.example.net.",
  });
  assert.equal(valueOf({ name: "v.example.net", type: "AAAA", address: "2001:db8::1" }), "2001:db8::1");
  const ps = [
    { field: "dns.records[1].address", message: "x", severity: "error" },
    { field: "dns.records[10]", message: "y", severity: "error" },
    { field: "dns.records[1]", message: "z", severity: "warning" },
  ];
  assert.deepEqual(
    recordProblems(ps, 1).map((p) => p.message),
    ["x", "z"],
  );
});
