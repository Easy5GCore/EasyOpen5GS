// Run: npm --prefix web test. The System page's History wording.
import { test } from "node:test";
import assert from "node:assert/strict";
import { describeSystemChange, schedule, systemHistoryGroups } from "./systemhistory.ts";

test("every group reads at least one audit action", () => {
  assert.deepEqual(
    systemHistoryGroups.map((g) => g.key),
    ["host", "os", "tls", "backup", "ha"],
  );
  for (const g of systemHistoryGroups) assert.ok(g.actions.length > 0, g.key);
});

test("schedules read as the Schedules card sets them", () => {
  assert.equal(schedule({ enabled: false }), "full backup off");
  assert.equal(schedule({ enabled: true, frequency: "daily", time: "02:30", targets: [] }), "full backup daily at 02:30");
  assert.equal(
    schedule({ enabled: true, frequency: "weekly", weekday: 0, time: "03:00", targets: ["a", "b"] }),
    "full backup weekly on Sunday at 03:00, copied to 2 targets",
  );
});

test("records are worded, settings changes list only what changed", () => {
  assert.deepEqual(describeSystemChange({ action: "host.settings", details: { hostname: "core-a" } }), {
    what: "Changed the hostname",
    detail: "to core-a",
  });
  assert.equal(
    describeSystemChange({
      action: "backup.settings",
      details: { before: { keep_full: 5, upload_limit_mb: 2048 }, after: { keep_full: 7, upload_limit_mb: 2048 } },
    }).detail,
    "full backups to keep 5 → 7",
  );
  assert.equal(
    describeSystemChange({ action: "backup.target.update", details: { before: { name: "old" }, after: { name: "nas" } } }).detail,
    "nas",
  );
  assert.equal(describeSystemChange({ action: "tls.issue", details: { dns_names: ["core.example.net"], ips: ["192.0.2.10"] } }).detail, "core.example.net, 192.0.2.10");
  assert.equal(describeSystemChange({ action: "something.else", target_id: "x" }).what, "something.else");
  assert.equal(describeSystemChange({ action: "host.settings", details: null }).detail, "");
});

test("describeSystemChange words the OS settings", () => {
  assert.equal(describeSystemChange({ action: "os.swap", details: { size_mb: 2048 } }).detail, "2048 MiB");
  assert.equal(describeSystemChange({ action: "os.swap", details: { size_mb: 0 } }).detail, "off");
  assert.equal(describeSystemChange({ action: "os.sysctl", details: { keys: ["vm.swappiness"] } }).detail, "vm.swappiness");
  assert.match(describeSystemChange({ action: "os.access", details: { enabled: true, listen: "mgmt", password_auth: false, break_glass_keys: 1 } }).detail, /keys only/);
  assert.equal(describeSystemChange({ action: "os.shutdown", details: { reason: "decommission" } }).what, "Shut the host down");
});
