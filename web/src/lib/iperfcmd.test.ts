// Run: npm --prefix web test. The iperf3 command builder and the Run test request.
import { test } from "node:test";
import assert from "node:assert/strict";
import { EMPTY_CMD, EMPTY_RUN, buildPhoneCommand, explainCommand, rateArg, runRequest, type CmdForm, type RunForm } from "./iperfcmd.ts";

const lim = { maxDuration: 60, bitrateLimit: 100 };
const form = (o: Partial<CmdForm> = {}): CmdForm => ({ ...EMPTY_CMD, address: "192.0.2.1", ...o });

test("builds the example command", () => {
  const r = buildPhoneCommand(form({ protocol: "udp", rateMbit: "2", duration: "20" }), lim);
  assert.equal(r.command, "iperf3 -c 192.0.2.1 -p 5201 -u -b 2M -t 20");
  assert.deepEqual(r.errors, []);
});

test("direction, streams, length and interval", () => {
  assert.match(buildPhoneCommand(form({ direction: "download" }), lim).command, / -R/);
  assert.match(buildPhoneCommand(form({ direction: "bidir" }), lim).command, / --bidir/);
  const r = buildPhoneCommand(form({ streams: "4", length: "1200", interval: "2", rateMbit: "0.5" }), lim);
  assert.equal(r.command, "iperf3 -c 192.0.2.1 -p 5201 -b 500K -t 10 -P 4 -l 1200 -i 2");
  assert.equal(rateArg(1.5), "1500K");
  assert.equal(rateArg(50), "50M");
});

test("validates against the server's limits and the values", () => {
  assert.match(buildPhoneCommand(form({ duration: "61" }), lim).errors.join(), /longer than 60/);
  assert.match(buildPhoneCommand(form({ rateMbit: "101" }), lim).errors.join(), /100 Mbit\/s/);
  assert.match(buildPhoneCommand(form({ protocol: "udp" }), lim).errors.join(), /UDP needs a rate/);
  assert.match(buildPhoneCommand(form({ address: "" }), lim).errors.join(), /address/);
  assert.match(buildPhoneCommand(form({ address: "300.1.1.1" }), lim).errors.join(), /IPv4/);
  assert.match(buildPhoneCommand(form({ port: "0" }), lim).errors.join(), /port/);
  assert.match(buildPhoneCommand(form({ protocol: "udp", rateMbit: "1", length: "70000" }), lim).errors.join(), /length/);
  assert.equal(buildPhoneCommand(form({ duration: "600", rateMbit: "500" }), { maxDuration: 0, bitrateLimit: 0 }).errors.length, 0);
});

test("every token of every built command is explained", () => {
  const forms: Partial<CmdForm>[] = [
    {},
    { protocol: "udp", rateMbit: "2", direction: "download", streams: "3", length: "1200", interval: "2" },
    { direction: "bidir", rateMbit: "10", duration: "30" },
  ];
  for (const o of forms) {
    const r = buildPhoneCommand(form(o), lim);
    assert.deepEqual(r.errors, []);
    for (const t of r.tokens) assert.ok(t.explain.length > 10, `${t.text} has no explanation`);
    assert.equal(r.tokens.map((t) => t.text).join(" "), r.command, "the explained tokens are the whole command");
  }
});

test("the core's own command is explained too", () => {
  const cmd = "iperf3 -c 192.0.2.5 -p 5201 -B 192.0.2.1 -4 --json-stream --forceflush -i 1 -t 20 --connect-timeout 5000 -u -b 2M -R -P 2 -l 1200";
  const toks = explainCommand(cmd);
  for (const t of toks) assert.ok(t.explain, `${t.text} is not explained`);
  assert.equal(toks.map((t) => t.text).join(" "), cmd);
});

const run = (o: Partial<RunForm> = {}): RunForm => ({ ...EMPTY_RUN, ip: "192.0.2.5", ...o });
const rlim = { max_duration_s: 60, max_rate_mbit: 100, max_streams: 8, max_concurrent: 4 };

test("run request: fields, limits, UDP rate, no UE", () => {
  const ok = runRequest(run({ protocol: "udp", direction: "upload", rateMbit: "2.5", duration: "20", streams: "2", length: "1200" }), rlim);
  assert.deepEqual(ok.body, { ip: "192.0.2.5", protocol: "udp", direction: "upload", port: 5201, rate_mbit: 2.5, duration_s: 20, streams: 2, length: 1200 });
  assert.match(runRequest(run({ ip: "" }), rlim).errors.join(), /Pick a connected UE/);
  assert.match(runRequest(run({ protocol: "udp" }), rlim).errors.join(), /UDP needs a rate/);
  assert.match(runRequest(run({ rateMbit: "101" }), rlim).errors.join(), /limit of 100/);
  assert.match(runRequest(run({ duration: "61" }), rlim).errors.join(), /limit of 60/);
  assert.match(runRequest(run({ streams: "9" }), rlim).errors.join(), /1 to 8/);
  assert.equal(runRequest(run({ rateMbit: "" }), rlim).body?.rate_mbit, undefined);
});
