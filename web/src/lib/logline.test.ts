// Run: npm --prefix web test. The log viewer's JSON and logfmt line parser.
import { test } from "node:test";
import assert from "node:assert/strict";
import { fieldValueText, levelPriority, parseLogLine } from "./logline.ts";

test("splits a Go slog JSON line (the API's own log)", () => {
  const p = parseLogLine(
    '{"time":"2026-12-17T12:13:44.1Z","level":"WARN","msg":"http","method":"GET","path":"/api/v1/system","status":200,"duration_ms":3,"ip":"192.0.2.10"}',
  );
  assert.ok(p);
  assert.equal(p.format, "json");
  assert.equal(p.message, "http");
  assert.equal(p.priority, 4);
  assert.deepEqual(
    p.fields.map((f) => `${f.key}=${f.value}`),
    ["method=GET", "path=/api/v1/system", "status=200", "duration_ms=3", "ip=192.0.2.10"],
  );
});

test("maps every level word to the syslog scale", () => {
  assert.equal(levelPriority("DEBUG"), 7);
  assert.equal(levelPriority("DEBUG-4"), 7);
  assert.equal(levelPriority("INFO"), 6);
  assert.equal(levelPriority("INFO+2"), 6);
  assert.equal(levelPriority("notice"), 5);
  assert.equal(levelPriority("warn"), 4);
  assert.equal(levelPriority("WARNING"), 4);
  assert.equal(levelPriority("eror"), 3);
  assert.equal(levelPriority("ERROR"), 3);
  assert.equal(levelPriority("crit"), 2);
  assert.equal(levelPriority("fatal"), 2);
  assert.equal(levelPriority("loud"), undefined);
  assert.equal(levelPriority("constructor"), undefined);
});

test("flattens groups, keeps arrays and nulls, drops only a timestamp", () => {
  const p = parseLogLine(
    '{"time":"2026-12-17T12:13:44Z","level":"INFO","msg":"agent listening","req":{"id":7,"peer":{"ip":"192.0.2.1"}},"tags":["a","b"],"err":null,"t":"not a time"}',
  );
  assert.ok(p);
  assert.deepEqual(
    p.fields.map((f) => `${f.key}=${f.value}`),
    ["req.id=7", "req.peer.ip=192.0.2.1", 'tags=["a","b"]', "err=null", "t=not a time"],
  );
});

test("reads a message key and lower-case levels (other loggers)", () => {
  const p = parseLogLine('{"level":"debug","caller":"transportLayer","message":"Server transaction initialized"}');
  assert.ok(p);
  assert.equal(p.message, "Server transaction initialized");
  assert.equal(p.priority, 7);
  assert.deepEqual(p.fields, [{ key: "caller", value: "transportLayer" }]);
});

test("a JSON line without a level keeps the journal priority", () => {
  const p = parseLogLine('{"msg":"no level here","n":1}');
  assert.ok(p);
  assert.equal(p.priority, undefined);
  assert.equal(p.message, "no level here");
});

test("leaves other JSON and text alone", () => {
  assert.equal(parseLogLine('{"imsi":"001010000000001","sqn":5}'), null); // neither message nor level
  assert.equal(parseLogLine("[1,2,3]"), null);
  assert.equal(parseLogLine("{not json}"), null);
  assert.equal(parseLogLine("12/17 04:36:00.123: [amf] INFO: x (../src/amf/x.c:1)"), null);
  assert.equal(parseLogLine("Warning: unable to create schema link for type api.ComponentInfo"), null);
  assert.equal(parseLogLine("Started easyopen5gs-api.service - EasyOpen5GS API."), null);
  assert.equal(parseLogLine("key=value then free text"), null);
  assert.equal(parseLogLine("a=1"), null);
});

test("splits Grafana's logfmt", () => {
  const p = parseLogLine(
    'logger=provisioning.dashboard t=2026-12-17T12:13:42.294284831Z level=info msg="finished to provision dashboards" count=12',
  );
  assert.ok(p);
  assert.equal(p.format, "logfmt");
  assert.equal(p.message, "finished to provision dashboards");
  assert.equal(p.priority, 6);
  assert.deepEqual(
    p.fields.map((f) => `${f.key}=${f.value}`),
    ["logger=provisioning.dashboard", "count=12"],
  );
});

test("logfmt: escapes, '=' in values, Prometheus slog text", () => {
  const p = parseLogLine(
    'time=2026-12-17T12:13:42.190Z level=WARN source=main.go:12 msg="say \\"hi\\"\\tnow" query=a=b version="(version=3.0.0, branch=HEAD)"',
  );
  assert.ok(p);
  assert.equal(p.priority, 4);
  assert.equal(p.message, 'say "hi"\tnow');
  assert.deepEqual(
    p.fields.map((f) => `${f.key}=${f.value}`),
    ["source=main.go:12", "query=a=b", "version=(version=3.0.0, branch=HEAD)"],
  );
  assert.equal(parseLogLine('level=info msg="unterminated'), null);
  assert.equal(parseLogLine('level=info msg="x"y'), null);
});

test("keeps masked values exactly as the agent sent them", () => {
  const masked = '{"time":"2026-12-17T12:13:44Z","level":"INFO","msg":"login","password":"«redacted»","k":"****"}';
  const p = parseLogLine(masked);
  assert.ok(p);
  assert.deepEqual(p.fields, [
    { key: "password", value: "«redacted»" },
    { key: "k", value: "****" },
  ]);
});

test("quotes field values with blanks", () => {
  assert.equal(fieldValueText("GET"), "GET");
  assert.equal(fieldValueText("two words"), '"two words"');
  assert.equal(fieldValueText(""), '""');
});
