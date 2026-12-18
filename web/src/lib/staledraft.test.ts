// Run: npm --prefix web test.
import { test } from "node:test";
import assert from "node:assert/strict";
import { draftWarnings, MERGED_NOTE, rebaseMessage } from "./staledraft.ts";

test("a clean rebase says where the edits went", () => {
  const m = rebaseMessage({ applied: true, files: [{ rel: "upf.yaml", result: "rebased" }, { rel: "amf.yaml", result: "dropped" }] });
  assert.equal(m.ok, true);
  assert.match(m.text, /upf\.yaml: your edits now sit on the current live file/);
  assert.match(m.text, /amf\.yaml: the live file already has your edits/);
});

test("a refused rebase names the conflicts and changes nothing", () => {
  const m = rebaseMessage({
    applied: false,
    files: [
      { rel: "upf.yaml", result: "conflict", conflicts: ['near line 9: yours "level: debug", new "level: warning"'] },
      { rel: "sgwu.yaml", result: "no_base" },
      { rel: "smf.yaml", result: "not_needed" },
    ],
  });
  assert.equal(m.ok, false);
  assert.match(m.text, /^Nothing was changed/);
  assert.match(m.text, /upf\.yaml: .*near line 9/);
  assert.match(m.text, /sgwu\.yaml: the version the draft was made from/);
  assert.doesNotMatch(m.text, /smf\.yaml/);
});

test("the core review warns first about drafts the deployment makes stale", () => {
  const w = draftWarnings([
    { component: "amf", title: "AMF", files: ["/etc/open5gs/amf.yaml"] },
    { component: "upf", title: "UPF", files: ["/etc/open5gs/upf.yaml"], touched: ["/etc/open5gs/upf.yaml"] },
    { component: "smf", title: "SMF", files: ["/etc/open5gs/smf.yaml"], stale: ["/etc/open5gs/smf.yaml"] },
  ]);
  assert.deepEqual(w.map((x) => [x.component, x.tone]), [["smf", "warn"], ["upf", "warn"], ["amf", "info"]]);
  assert.match(w[1].text, /rewrites upf\.yaml/);
  assert.match(w[0].text, /both the draft and the live file changed/);
  assert.deepEqual(draftWarnings(undefined), []);
});

test("the merged note names what happened and that nothing was overwritten", () => {
  assert.match(MERGED_NOTE, /changed outside EasyOpen5GS/);
  assert.match(MERGED_NOTE, /merged onto it/);
});
