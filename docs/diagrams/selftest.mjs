#!/usr/bin/env node
// Proves the checks bite: each case draws a small diagram with one known
// fault and must be rejected; the clean case must pass.
import { writeFileSync, mkdtempSync, rmSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { pathToFileURL } from 'node:url';
import { Diagram, check } from './engine.mjs';
import { browser } from './render.mjs';
import { page } from './page.mjs';

const base = () => {
  const d = new Diagram({ id: 't', title: 'Self Test', subtitle: 'Checks', width: 900, height: 420 });
  d.box({ id: 'a', kind: 'host', x: 40, y: 100, w: 200, title: 'Box A', rows: [{ t: 'text', v: 'Left' }] });
  d.box({ id: 'b', kind: 'host', x: 640, y: 100, w: 200, title: 'Box B', rows: [{ t: 'text', v: 'Right' }] });
  d.box({ id: 'c', kind: 'host', x: 340, y: 300, w: 200, title: 'Box C', rows: [{ t: 'text', v: 'Below' }] });
  d.edge({ id: 'ab', kind: 'link', from: { box: 'a', side: 'right' }, to: { box: 'b', side: 'left' } });
  return d;
};
const cases = {
  clean: [d => d, 0],
  // a vertical line from C up across the A to B line
  crossing: [d => d.edge({ id: 'cx', kind: 'link', pts: [[440, 300], [440, 80], [460, 80]] }) && d, 1],
  through: [d => d.edge({ id: 'th', kind: 'link', pts: [[140, 152], [140, 340], [600, 340]] }) && d, 1],
  label: [d => (d.edges[0].labels.push({ text: 'A Label That Runs Into Box B and Beyond It', side: 'above', t: 0.95 }), d), 1],
  pill: [d => (d.box({ id: 'p', kind: 'host', x: 340, y: 100, w: 120, rows: [{ t: 'pills', cols: 1, items: [{ a: '10.10.51.39', l: 'A Long Label' }] }] }), d), 1],
};
const dir = mkdtempSync(join(tmpdir(), 'diagrams-selftest-'));
const b = await browser();
let bad = 0;
try {
  for (const [name, [mk, expectFail]] of Object.entries(cases)) {
    const d = mk(base());
    const f = join(dir, `${name}.html`); writeFileSync(f, page(d.svg()));
    await b.load(pathToFileURL(f).href, d.W, d.H, 1);
    const r = check(d, await b.measure());
    const ok = expectFail ? r.problems.length > 0 : r.problems.length === 0;
    if (!ok) bad++;
    console.log(`${ok ? 'ok  ' : 'FAIL'} ${name}: ${r.problems.length ? r.problems.join('; ') : 'no problems'}`);
  }
} finally { b.close(); rmSync(dir, { recursive: true, force: true }); }
process.exit(bad ? 1 : 0);
