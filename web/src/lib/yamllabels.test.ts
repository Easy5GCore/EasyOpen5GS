// Run: npm --prefix web test.
import { test } from "node:test";
import assert from "node:assert/strict";
import { yamlRowLabels, yamlSegments } from "./yamllabels.ts";

test("segments drop the kind and the repeat suffix", () => {
  assert.deepEqual(yamlSegments("yaml:amf.ngap.server[1].port#2"), ["amf", "ngap", "server[1]", "port"]);
});

test("labels are the path below the shared prefix", () => {
  assert.deepEqual(yamlRowLabels(["yaml:logger.file.path", "yaml:logger.default.timestamp", "yaml:logger.level"]), [
    "file.path",
    "default.timestamp",
    "level",
  ]);
  assert.deepEqual(yamlRowLabels(["yaml:amf.ngap.server[0].address", "yaml:amf.ngap.server[1].address"]), [
    "server[0].address",
    "server[1].address",
  ]);
});

test("a single row or identical parents keep the last segment", () => {
  assert.deepEqual(yamlRowLabels(["yaml:global.max.ue"]), ["ue"]);
  assert.deepEqual(yamlRowLabels(["yaml:global.max.ue", "yaml:global.max.peer"]), ["ue", "peer"]);
  assert.deepEqual(yamlRowLabels([]), []);
});
