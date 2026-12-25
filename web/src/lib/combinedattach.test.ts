// Run: npm --prefix web test. The combined-attach switch's explanations.
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  COMBINED_ATTACH_HINT,
  COMBINED_ATTACH_INTRO,
  COMBINED_ATTACH_LABEL,
  COMBINED_ATTACH_TERMS,
  COMBINED_ATTACH_TITLE,
  combinedAttachStatus,
} from "./combinedattach.ts";

test("every token the card shows is explained", () => {
  for (const [key, t] of Object.entries(COMBINED_ATTACH_TERMS)) {
    assert.ok(t.help.length > 30 && t.help.endsWith("."), `${key}: ${t.help}`);
  }
  // Every upper-case token of the card's texts (title, intro, switch, the
  // status line and the terms themselves) is the label of a term.
  const labels = new Set(Object.values(COMBINED_ATTACH_TERMS).flatMap((t) => t.label.split(/[ /]+/)));
  const texts = [
    COMBINED_ATTACH_TITLE,
    COMBINED_ATTACH_INTRO,
    COMBINED_ATTACH_LABEL,
    COMBINED_ATTACH_HINT,
    combinedAttachStatus(true),
    combinedAttachStatus(false),
    ...Object.values(COMBINED_ATTACH_TERMS).map((t) => t.help),
  ].join(" ");
  const tokens = new Set(texts.match(/\b[A-Z][A-Z0-9]+\b/g) ?? []);
  for (const tk of tokens) assert.ok(labels.has(tk), `${tk} has no explanation`);
  assert.ok(tokens.size >= 8);
  // SGs is lower-case at its end, so the token scan misses it: it has a term anyway.
  assert.ok(labels.has("SGs"));
});

test("the texts say what the switch does and why", () => {
  assert.match(COMBINED_ATTACH_INTRO, /no SGs link to an MSC\/VLR/);
  assert.match(COMBINED_ATTACH_INTRO, /CS fallback \(CSFB\) cannot work/);
  assert.match(COMBINED_ATTACH_HINT, /^Off by default: /);
  assert.match(COMBINED_ATTACH_HINT, /EMM cause #18 \(CS domain not available\)/);
  assert.match(COMBINED_ATTACH_HINT, /turns LTE off instead/);
  assert.match(COMBINED_ATTACH_HINT, /restarts the MME/);
});

test("the status line is Title Case Label: Value", () => {
  assert.equal(combinedAttachStatus(true), "Combined Attach: EPS Only");
  assert.equal(combinedAttachStatus(false), "Combined Attach: Combined");
  assert.equal(combinedAttachStatus(undefined), "Combined Attach: Combined");
});
